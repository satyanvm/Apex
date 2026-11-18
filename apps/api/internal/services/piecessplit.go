package services

// piecessplit.go splits a request into steps before the embedding prefilter.
//
// The prefilter embeds the whole prompt as ONE vector. A request with five
// distinct jobs ("on a Shopify order, add a Sheets row, text the customer, post
// in Slack, email a weekly summary") becomes an average of all five, so each
// job is diluted and a minor one can rank below clusters that merely match the
// overall theme. Plain phrasing hurts too: "text me" ranked the SMS piece 141st.
//
// With PLANNER_SPLIT=on, one small-model call rewrites the request as short
// steps in integration vocabulary ("send an SMS text message"). When it returns
// at least PLANNER_SPLIT_MIN_STEPS steps, every step is embedded on its own and
// the per-step rankings are merged round-robin with the whole-prompt ranking,
// so each step is guaranteed a share of the prefilter's slots. Below the
// threshold the whole-prompt ranking is used as before.
//
// The split only changes which clusters reach the router. The router, map and
// reduce stages still read the user's original prompt.
//
// Like every other stage, a failed split call fails the compile.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

const splitTimeout = 45 * time.Second

// splitMaxSteps bounds how many steps are embedded: one embedding call each.
const splitMaxSteps = 12

// splitEnabled reports whether PLANNER_SPLIT is on (default off).
func splitEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(envOr("PLANNER_SPLIT", "off"))) {
	case "on", "1", "true", "yes":
		return true
	}
	return false
}

// splitMinSteps is the step count at which per-step ranking is used. The
// default is 1 (always) because planeval measured it best: two-step prompts
// gained the most, and even one-step prompts gain from the rewrite into catalog
// vocabulary (evals.md, "Prompt split").
func splitMinSteps() int { return envInt("PLANNER_SPLIT_MIN_STEPS", 1) }

// splitModel is the model for the split call; it defaults to the map model.
func splitModel() string { return envOr("PLANNER_SPLIT_MODEL", mapModel()) }

const splitSystem = `You break a user's automation request into the separate capabilities it needs,
so each can be searched for in an integration catalog.
Return JSON: {"steps": ["...", ...]}. One step per distinct trigger or action, in order.
Write each step as a short phrase in the vocabulary an integration catalog would use,
naming the service when the user names or clearly implies one, and spelling out what
casual phrasing means ("text me" -> "send an SMS text message"; "ping the team" -> "post
a message to a team chat channel"). Do not add steps the request does not need.
At most 12 steps.`

// splitPrompt asks the map model for the request's steps.
func splitPrompt(ctx context.Context, prompt string) ([]string, error) {
	raw, err := planLLMWith(withLLMStage(ctx, "split"), splitModel(), 1024, splitTimeout, splitSystem,
		[]llmMsg{{Role: "user", Content: "Request: " + prompt}})
	if err != nil {
		return nil, fmt.Errorf("prompt split: %w", err)
	}
	steps, err := parseSplitSteps(raw)
	if err != nil {
		return nil, fmt.Errorf("prompt split: %w", err)
	}
	return steps, nil
}

// parseSplitSteps reads {"steps": [...]}, trimming, dropping blanks and
// duplicates, and capping at splitMaxSteps.
func parseSplitSteps(raw string) ([]string, error) {
	var out struct {
		Steps []string `json:"steps"`
	}
	if err := json.Unmarshal([]byte(extractJSON(raw)), &out); err != nil {
		return nil, fmt.Errorf("unparseable JSON: %w", err)
	}
	seen := map[string]bool{}
	steps := make([]string, 0, len(out.Steps))
	for _, s := range out.Steps {
		s = strings.TrimSpace(s)
		k := strings.ToLower(s)
		if s == "" || seen[k] {
			continue
		}
		seen[k] = true
		steps = append(steps, s)
		if len(steps) == splitMaxSteps {
			break
		}
	}
	return steps, nil
}

// embedQueries embeds every text concurrently, keeping the input order.
func embedQueries(ctx context.Context, model string, dims int, texts []string) ([][]float32, error) {
	vecs := make([][]float32, len(texts))
	errs := make([]error, len(texts))
	var wg sync.WaitGroup
	for i, text := range texts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vecs[i], errs[i] = embedQuery(ctx, model, dims, text)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("embedding query %d (%q): %w", i, truncateStr(texts[i], 60), err)
		}
	}
	return vecs, nil
}

// interleaveRankings merges ranked lists round-robin: rank 1 of each list,
// then rank 2 of each, and so on, skipping clusters already taken. A cluster
// that one list ranks highly survives even if the others rank it low, which is
// the point: a step that is a small part of the request still gets its share.
// It stops at topN (topN <= 0 means no limit).
func interleaveRankings(rankings [][]string, topN int) []string {
	seen := map[string]bool{}
	var out []string
	for depth := 0; ; depth++ {
		progressed := false
		for _, r := range rankings {
			if depth >= len(r) {
				continue
			}
			progressed = true
			if k := r[depth]; !seen[k] {
				seen[k] = true
				out = append(out, k)
				if topN > 0 && len(out) == topN {
					return out
				}
			}
		}
		if !progressed {
			return out
		}
	}
}
