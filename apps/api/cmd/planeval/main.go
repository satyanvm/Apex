package main

// planeval scores the workflow planner stage by stage against a golden set and
// stores every result in Postgres. For each case it records what the prefilter,
// router, map phase and reduce model did (services.PlanTrace), then reports
// node-level recall after each stage, precision of the reduce context, graph
// checks, and an LLM judge's verdict.
//
// Run from apps/api. It costs money unless everything is cached:
//
//	go run ./cmd/planeval -stages retrieval                     # no reduce, no judge
//	go run ./cmd/planeval -stages all -budget-usd 3             # the full pipeline
//	go run ./cmd/planeval -stages all -cache replay             # free; fails on any miss
//
// Every call goes through a response cache keyed on its exact input, so changing
// the reduce prompt re-runs only reduce and the judge. -samples draws independent
// responses per case. An errored case is reported as unanswered, never as zero.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/agently/api/internal/platform"
	"github.com/agently/api/internal/services"
	"github.com/joho/godotenv"
)

// pricesUSD is $ per 1M tokens (input, output); thinking bills as output.
// Source: ai.google.dev/gemini-api/docs/pricing, November 2026, under 200k input.
var pricesUSD = map[string][2]float64{
	"gemini-3.1-flash-lite":  {0.25, 1.50},
	"gemini-3.5-flash":       {1.50, 9.00},
	"gemini-3.1-pro-preview": {2.00, 12.00},
}

type result struct {
	Sample  int
	Error   string
	Trace   *services.PlanTrace
	Score   *caseScore
	Judge   *judgeResult
	CostUSD float64
}

func callCost(c services.LLMCall) float64 {
	if c.Cached {
		return 0
	}
	p := pricesUSD[c.Model]
	return (float64(c.InputTokens)*p[0] + float64(c.OutputTokens+c.ThinkingTokens)*p[1]) / 1e6
}

func main() {
	stages := flag.String("stages", "retrieval", "prefilter (embeddings only, no Gemini calls), retrieval (stop before reduce) or all")
	samples := flag.Int("samples", 1, "independent runs per case")
	split := flag.String("split", "dev", "dev, holdout or all")
	only := flag.String("cases", "", "comma-separated case ids (default: every case in the split)")
	cacheMode := flag.String("cache", "record", "record, replay or refresh")
	budget := flag.Float64("budget-usd", 3, "stop starting new cases once this much has been spent")
	parallel := flag.Int("parallel", 3, "cases run at once")
	judgeModel := flag.String("judge-model", "gemini-3.1-pro-preview", "model that grades final graphs")
	noJudge := flag.Bool("no-judge", false, "skip the LLM judge")
	note := flag.String("note", "", "free-text note stored with the run")
	verbose := flag.Bool("v", false, "print every missed slot")
	flag.Parse()
	// One at a time: godotenv.Load stops at the first file that is missing.
	for _, f := range []string{".env", "../.env", "../../.env"} {
		_ = godotenv.Load(f)
	}

	if *stages != "prefilter" && *stages != "retrieval" && *stages != "all" {
		fatal("-stages must be prefilter, retrieval or all")
	}
	if *cacheMode != "record" && *cacheMode != "replay" && *cacheMode != "refresh" {
		fatal("-cache must be record, replay or refresh")
	}
	cat := services.EvalCatalog()
	cases, problems := loadGolden(cat)
	if len(problems) > 0 {
		fatal("golden set is invalid:\n  " + strings.Join(problems, "\n  "))
	}
	cases = filterCases(cases, *split, *only)
	if len(cases) == 0 {
		fatal("no cases selected")
	}
	for _, c := range []string{services.PlannerConfig()["mapModel"].(string), services.PlannerConfig()["reduceModel"].(string), *judgeModel} {
		if _, ok := pricesUSD[c]; !ok {
			fatal("no price known for model " + c + ": add it to pricesUSD so the budget stays honest")
		}
	}

	ctx := context.Background()
	pool, err := platform.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		fatal(err.Error())
	}
	defer pool.Close()
	cache := &pgCache{pool: pool, mode: *cacheMode}

	sha, dirty := gitState()
	runID := time.Now().UTC().Format("20060102-150405") + "-" + sha[:min(7, len(sha))]
	cfg := services.PlannerConfig()
	cfg["judgeModel"] = *judgeModel
	cfg["split"] = *split
	cfg["cases"] = len(cases)
	if err := insertRun(ctx, pool, runRow{ID: runID, GitSHA: sha, GitDirty: dirty, Stages: *stages, Samples: *samples,
		CacheMode: *cacheMode, Config: cfg, CatalogHash: catalogHash(cat), GoldenHash: goldenHash(), BudgetUSD: *budget, Note: *note}); err != nil {
		fatal("insert run: " + err.Error())
	}
	fmt.Printf("run %s: %d cases × %d samples, stages=%s, cache=%s, budget $%.2f\n", runID, len(cases), *samples, *stages, *cacheMode, *budget)

	var (
		mu      sync.Mutex
		spent   float64
		stopped bool
		done    []scored
		wg      sync.WaitGroup
		sem     = make(chan struct{}, *parallel)
	)
	for _, c := range cases {
		for sample := 0; sample < *samples; sample++ {
			sem <- struct{}{}
			mu.Lock()
			over := spent >= *budget
			if over {
				stopped = true
			}
			mu.Unlock()
			if over {
				<-sem
				continue
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				res := runCase(ctx, c, sample, cache, cat, *stages, *noJudge, *judgeModel)
				err := insertResult(ctx, pool, runID, c, res)
				mu.Lock()
				defer mu.Unlock()
				spent += res.CostUSD
				done = append(done, scored{c, res})
				status := "ok"
				if res.Error != "" {
					status = "ERROR " + truncate(res.Error, 160)
				}
				if err != nil {
					status += " (store failed: " + err.Error() + ")"
				}
				fmt.Printf("[%3d] %-28s s%d $%.4f (total $%.3f) %s\n", len(done), c.ID, sample, res.CostUSD, spent, status)
			}()
		}
	}
	wg.Wait()

	sum := summarize(done, *stages)
	if err := finishRun(ctx, pool, runID, spent, stopped, sum); err != nil {
		fmt.Fprintln(os.Stderr, "finish run:", err)
	}
	printSummary(runID, sum, spent, stopped)
	if *verbose {
		printMisses(done)
	}
}

func filterCases(all []goldenCase, split, only string) []goldenCase {
	var want map[string]bool
	if only != "" {
		want = map[string]bool{}
		for _, id := range strings.Split(only, ",") {
			want[strings.TrimSpace(id)] = true
		}
	}
	var out []goldenCase
	for _, c := range all {
		if (split == "all" || c.Split == split) && (want == nil || want[c.ID]) {
			out = append(out, c)
		}
	}
	return out
}

func runCase(ctx context.Context, c goldenCase, sample int, cache services.LLMCache, cat map[string]services.EvalNode, stages string, noJudge bool, judgeModel string) *result {
	trace := &services.PlanTrace{Prompt: c.Prompt}
	ctx = services.WithPlanTrace(services.WithLLMCache(ctx, cache, sample), trace)
	res := &result{Sample: sample, Trace: trace}
	retrievalOnly := stages != "all"
	compile := func() error {
		if stages == "prefilter" {
			return services.PrefilterForEval(ctx, c.Prompt)
		}
		return services.CompileForEval(ctx, c.Prompt, retrievalOnly)
	}
	if err := compile(); err != nil {
		res.Error = err.Error()
		trace.Error = res.Error
	} else {
		s := scoreCase(c, trace, cat)
		res.Score = &s
		if !retrievalOnly && !noJudge {
			res.Judge = judge(ctx, judgeModel, c, trace, cat)
		}
	}
	for _, call := range trace.Calls {
		res.CostUSD += callCost(call)
	}
	return res
}

func gitState() (sha string, dirty bool) {
	out, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "unknown", true
	}
	status, _ := exec.Command("git", "status", "--porcelain").Output()
	return strings.TrimSpace(string(out)), len(status) > 0
}

func catalogHash(cat map[string]services.EvalNode) string {
	ids := make([]string, 0, len(cat))
	for id := range cat {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	h := sha256.New()
	for _, id := range ids {
		h.Write([]byte(id + "\x00" + cat[id].Schema + "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "planeval:", msg)
	os.Exit(1)
}
