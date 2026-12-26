package services

// plantrace.go records what every planner stage decided, without changing what
// it decides. Tracing and response caching both ride on the context, so the
// pipeline's signatures stay as they were and a compile with neither attached
// costs nothing extra.
//
// Consumers: cmd/planeval scores traces against the golden set, and the server
// stores one per real compile so precision is visible on production traffic.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/agently/api/internal/domain"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LLMCall is one model call as billed (or as replayed from the cache).
type LLMCall struct {
	Stage          string `json:"stage"`
	Model          string `json:"model"`
	InputTokens    int    `json:"inputTokens"`
	OutputTokens   int    `json:"outputTokens"`
	ThinkingTokens int    `json:"thinkingTokens"`
	Millis         int64  `json:"millis"`
	Cached         bool   `json:"cached"`
	Error          string `json:"error,omitempty"`
}

// PlanTrace is the record of one compile. Its stage fields are ordered the way
// the pipeline runs, and a field stays empty when the run stopped before it.
type PlanTrace struct {
	mu sync.Mutex

	Prompt string `json:"prompt"`
	// SplitSteps is what the split call returned (empty when the split is off).
	// SplitUsed says whether there were enough steps to rank by them.
	SplitSteps []string `json:"splitSteps,omitempty"`
	SplitUsed  bool     `json:"splitUsed,omitempty"`
	// PrefilterRanking is every cluster best-first, not just the survivors, so
	// recall at any cutoff can be computed without re-running.
	PrefilterRanking []string `json:"prefilterRanking,omitempty"`
	PrefilterKept    int      `json:"prefilterKept"`
	Routed           []string `json:"routed,omitempty"` // the router's own order
	// RouterPicked counts the slugs the router named; RouterInvented lists the
	// ones that were not in the directory it was shown (dropped).
	RouterPicked   int                 `json:"routerPicked"`
	RouterInvented []string            `json:"routerInvented,omitempty"`
	MapByCluster   map[string][]string `json:"mapByCluster,omitempty"`
	// MapPicked counts the ids the map calls named; MapInvented lists, by
	// cluster, ids that were not in that cluster's index (dropped).
	MapPicked      int                 `json:"mapPicked"`
	MapInvented    map[string][]string `json:"mapInvented,omitempty"`
	Selected       []string            `json:"selected,omitempty"` // non-builtin ids sent to the reduce model
	EstimatedNodes int                 `json:"estimatedNodes,omitempty"`
	Sectioned      bool                `json:"sectioned,omitempty"`
	RepairRounds   int                 `json:"repairRounds"`
	Complaints     []string            `json:"complaints,omitempty"`
	Nodes          []domain.GraphNode  `json:"nodes,omitempty"`
	Schedule       *string             `json:"schedule,omitempty"`
	DefaultInput   map[string]any      `json:"defaultInput,omitempty"`
	Calls          []LLMCall           `json:"calls,omitempty"`
	Error          string              `json:"error,omitempty"`
}

// update applies fn under the trace's lock; map calls run concurrently. A nil
// trace is the normal case outside an instrumented compile.
func (t *PlanTrace) update(fn func(*PlanTrace)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	fn(t)
}

type planTraceKey struct{}

// WithPlanTrace attaches t so every stage under ctx records into it.
func WithPlanTrace(ctx context.Context, t *PlanTrace) context.Context {
	return context.WithValue(ctx, planTraceKey{}, t)
}

func traceOf(ctx context.Context) *PlanTrace {
	t, _ := ctx.Value(planTraceKey{}).(*PlanTrace)
	return t
}

// PlanTraceSink, when set, receives the trace of every compile that actually ran
// (plan-cache hits ran nothing). It is called synchronously and must not block.
var PlanTraceSink func(*PlanTrace)

type llmStageKey struct{}

// withLLMStage labels the model calls under ctx for per-stage cost reporting.
func withLLMStage(ctx context.Context, stage string) context.Context {
	return context.WithValue(ctx, llmStageKey{}, stage)
}

/* ------------------------------ response cache ------------------------------ */

// LLMCacheEntry is one stored model response.
type LLMCacheEntry struct {
	Response       string
	InputTokens    int
	OutputTokens   int
	ThinkingTokens int
}

// LLMCache stores model responses by exact input. Get's error aborts the call:
// a replay-only cache uses it to refuse a miss rather than spend money.
type LLMCache interface {
	Get(ctx context.Context, key string) (LLMCacheEntry, bool, error)
	Put(ctx context.Context, key, model string, e LLMCacheEntry) error
}

type llmCacheKey struct{}

type llmCacheBinding struct {
	cache  LLMCache
	sample int
}

// WithLLMCache makes model calls under ctx read through cache. sample is part of
// the key, so repeated samples of one prompt are independent draws that each
// replay exactly.
func WithLLMCache(ctx context.Context, cache LLMCache, sample int) context.Context {
	return context.WithValue(ctx, llmCacheKey{}, llmCacheBinding{cache, sample})
}

func llmKey(model string, maxTokens, sample int, system string, msgs []llmMsg) string {
	raw, _ := json.Marshal([]any{model, maxTokens, sample, system, msgs})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// llmUsage is where a provider path reports the token counts of its response.
type llmUsage struct{ input, output, thinking int }

type llmUsageKey struct{}

func usageOf(ctx context.Context) *llmUsage {
	u, _ := ctx.Value(llmUsageKey{}).(*llmUsage)
	return u
}

// planLLMWith is the single choke point for planner model calls: it serves the
// cache when one is attached, then dispatches, then records the call.
func planLLMWith(ctx context.Context, model string, maxTokens int, timeout time.Duration, system string, msgs []llmMsg) (string, error) {
	trace := traceOf(ctx)
	binding, cached := ctx.Value(llmCacheKey{}).(llmCacheBinding)
	if trace == nil && !cached {
		return dispatchLLM(ctx, model, maxTokens, timeout, system, msgs)
	}
	stage, _ := ctx.Value(llmStageKey{}).(string)
	call := LLMCall{Stage: stage, Model: model}
	record := func() { trace.update(func(t *PlanTrace) { t.Calls = append(t.Calls, call) }) }

	var key string
	if cached {
		key = llmKey(model, maxTokens, binding.sample, system, msgs)
		e, ok, err := binding.cache.Get(ctx, key)
		if err != nil {
			return "", fmt.Errorf("llm cache: %w", err)
		}
		if ok {
			call.Cached = true
			call.InputTokens, call.OutputTokens, call.ThinkingTokens = e.InputTokens, e.OutputTokens, e.ThinkingTokens
			record()
			return e.Response, nil
		}
	}

	usage := &llmUsage{}
	start := time.Now()
	out, err := dispatchLLM(context.WithValue(ctx, llmUsageKey{}, usage), model, maxTokens, timeout, system, msgs)
	call.Millis = time.Since(start).Milliseconds()
	call.InputTokens, call.OutputTokens, call.ThinkingTokens = usage.input, usage.output, usage.thinking
	if err != nil {
		call.Error = truncateStr(err.Error(), 300)
		record()
		return "", err
	}
	record()
	if cached {
		e := LLMCacheEntry{Response: out, InputTokens: usage.input, OutputTokens: usage.output, ThinkingTokens: usage.thinking}
		if err := binding.cache.Put(ctx, key, model, e); err != nil {
			return "", fmt.Errorf("llm cache: %w", err)
		}
	}
	return out, nil
}

/* ------------------------------- eval surface ------------------------------- */

// EvalNode is what the eval needs to know about a catalog node.
type EvalNode struct {
	Cluster     string
	Kind        string
	Builtin     bool
	Schema      string
	SchemaChars int
}

// EvalCatalog returns every catalog node keyed by id.
func EvalCatalog() map[string]EvalNode {
	cat := LoadCatalog()
	out := make(map[string]EvalNode, len(cat.ByID))
	for id, n := range cat.ByID {
		s := nodeSchema(n, nil)
		out[id] = EvalNode{Cluster: n.Cluster, Kind: n.Kind, Builtin: n.Cluster == "builtin", Schema: s, SchemaChars: len(s)}
	}
	return out
}

// CompileForEval runs the pipeline the way CompilePrompt does, minus the plan
// cache (repeated samples must be real runs) and minus the trace sink. With
// retrievalOnly it stops once the reduce model's context is known.
func CompileForEval(ctx context.Context, prompt string, retrievalOnly bool) error {
	cat := LoadCatalog()
	selected, err := mapPhase(ctx, cat, prompt)
	if err != nil {
		return err
	}
	if retrievalOnly {
		return nil
	}
	p := newPlan()
	nodes, err := authorGraph(ctx, cat, reduceSystemPrompt(cat, selected, credentialAvailability(ctx)), prompt, &p)
	if err != nil {
		return err
	}
	p.Nodes = nodes
	pruneUnusedInput(&p)
	traceOf(ctx).update(func(t *PlanTrace) { t.Nodes, t.Schedule, t.DefaultInput = nodes, p.Schedule, p.DefaultInput })
	return nil
}

// PrefilterForEval runs only the embedding prefilter (with the prompt split
// when it is on) over every non-builtin cluster, recording into the trace on
// ctx. It needs no router or map model, so it can run on local models alone.
func PrefilterForEval(ctx context.Context, prompt string) error {
	cat := LoadCatalog()
	var keys []string
	for _, key := range cat.sortedClusters() {
		if key != "builtin" {
			keys = append(keys, key)
		}
	}
	_, err := prefilterPieceClusters(ctx, cat, prompt, keys, routerPrefilterTop)
	return err
}

// EvalLLM is a one-shot JSON model call for the eval's judge; it honours the
// trace and cache on ctx.
func EvalLLM(ctx context.Context, model string, maxTokens int, timeout time.Duration, system, user string) (string, error) {
	raw, err := planLLMWith(withLLMStage(ctx, "judge"), model, maxTokens, timeout, system, []llmMsg{{Role: "user", Content: user}})
	if err != nil {
		return "", err
	}
	return extractJSON(raw), nil
}

// PlannerConfig is the effective pipeline configuration, recorded with each eval
// run so results are only ever compared knowing what produced them.
func PlannerConfig() map[string]any {
	return map[string]any{
		"mapModel":      mapModel(),
		"reduceModel":   reduceModel(),
		"embedModel":    embedModel(),
		"embedDims":     embedDims(),
		"maxClusters":   maxClusterCalls(),
		"prefilterTop":  routerPrefilterTop,
		"split":         splitEnabled(),
		"splitMinSteps": splitMinSteps(),
		"splitModel":    splitModel(),
	}
}

// TraceUsage summarises a trace: how many non-builtin nodes the reduce model was
// given, how many non-builtin types the graph uses, and any type it used without
// having been given it (the validator accepts those: it checks the whole catalog).
func TraceUsage(t *PlanTrace) (selected, used int, usedNotSent []string) {
	cat := LoadCatalog()
	sent := make(map[string]bool, len(t.Selected))
	for _, id := range t.Selected {
		sent[id] = true
	}
	seen := map[string]bool{}
	for _, n := range t.Nodes {
		spec, ok := cat.ByID[n.Type]
		if !ok || spec.Cluster == "builtin" || seen[n.Type] {
			continue
		}
		seen[n.Type] = true
		used++
		if !sent[n.Type] {
			usedNotSent = append(usedNotSent, n.Type)
		}
	}
	return len(t.Selected), used, usedNotSent
}

// InsertPlanTrace stores the trace of one real compile in plan_traces.
func InsertPlanTrace(ctx context.Context, pool *pgxpool.Pool, t *PlanTrace) error {
	raw, err := json.Marshal(t)
	if err != nil {
		return fmt.Errorf("marshal plan trace: %w", err)
	}
	selected, used, notSent := TraceUsage(t)
	if notSent == nil {
		notSent = []string{}
	}
	_, err = pool.Exec(ctx, `INSERT INTO plan_traces (prompt, error, selected_count, used_count, used_not_sent, trace)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)`, t.Prompt, t.Error, selected, used, notSent, string(raw))
	return err
}
