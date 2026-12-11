package services

// piecesrouter.go selects which catalog clusters enter the map phase — both
// pieces.<slug> clusters and the hand-written dozen.
//
// The cluster universe (~700 pieces + 12 hand-written) is far too large for
// one map call per cluster, but NOT too large to describe whole: one line per
// cluster listing every action label is only ~35k tokens. So selection is a
// single small-model ROUTING call over that full directory — semantic, unlike
// the removed lexical term-overlap prescreen.
//
// The directory is prefiltered by the embedding sidecar (piecesembed.go) to the
// top-scoring clusters first, shrinking the router prompt. Hand-written
// clusters are embedded and ranked like pieces; none gets a free pass. Neither stage
// degrades: a missing sidecar or a router failure fails the compile with its
// reason. The lexical term-overlap prescreen that used to catch these is gone;
// it could not see synonyms ("spreadsheet" never found google-sheets), so
// falling back to it produced a confidently wrong graph rather than an error.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// routerPrefilterTop bounds the directory when embeddings are available: the
// top-N pieces by best-matching action similarity. Generous on purpose — the
// prefilter exists for recall, the router for precision.
const routerPrefilterTop = 100

// routerTimeout allows for the larger directory prompt (~35k tokens full,
// ~5k prefiltered) while keeping plan latency interactive.
// Generous enough to wait out one free-tier per-minute rate limit (geminiPost).
const routerTimeout = 75 * time.Second

// customAPICall is boilerplate present in most pieces; stated once in the
// directory header instead of repeated ~455 times.
const customAPICall = "Custom API Call"

// clusterDirectory renders one entry per cluster: slug, display name,
// categories, then EVERY action label (and trigger labels, marked) — no
// truncation, so no capability is invisible to the router. Keys are rendered
// in the given order (prefilter relevance order, or alphabetical for the full
// directory). Hand-written cluster keys ("communication", …) render the same
// way; their key doubles as the slug.
func clusterDirectory(cat *Catalog, keys []string) string {
	var b strings.Builder
	b.WriteString("Every piece also exposes a \"" + customAPICall + "\" action (arbitrary authenticated call to that service's API); it is omitted from the lists below.\n\n")
	for _, key := range keys {
		f, ok := cat.Clusters[key]
		if !ok {
			continue
		}
		slug := strings.TrimPrefix(key, "pieces.")
		b.WriteString(slug)
		b.WriteString(" — ")
		b.WriteString(strings.TrimSuffix(f.Label, " (Activepieces)"))
		if len(f.Categories) > 0 {
			b.WriteString(" [" + strings.Join(f.Categories, ", ") + "]")
		}
		b.WriteString(": ")
		var actions, triggers []string
		for _, n := range f.Nodes {
			if n.Label == customAPICall {
				continue
			}
			if n.Kind == "trigger" {
				triggers = append(triggers, n.Label)
			} else {
				actions = append(actions, n.Label)
			}
		}
		b.WriteString(strings.Join(actions, "; "))
		if len(triggers) > 0 {
			if len(actions) > 0 {
				b.WriteString(" | ")
			}
			b.WriteString("triggers: " + strings.Join(triggers, "; "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// routeClusters picks up to max cluster keys (piece AND hand-written) for the
// map phase with one small-model call over the cluster directory. The returned
// order is the model's own ranking, most relevant first. Any failure (no key,
// timeout, junk output, nothing valid) is returned as an error and fails the
// compile.
func routeClusters(ctx context.Context, cat *Catalog, prompt string, clusterKeys []string, max int) ([]string, error) {
	if len(clusterKeys) == 0 {
		return nil, nil // nothing to route is a valid answer, not a failure
	}

	stage := startCompileStage(ctx, "route", 0, fmt.Sprintf("Searching %d integrations", len(clusterKeys)))

	// Recall layer: embeddings shrink the directory before the router reads it.
	keys, err := prefilterPieceClusters(ctx, cat, prompt, clusterKeys, routerPrefilterTop)
	if err != nil {
		stage.failed(CompileEvent{})
		return nil, fmt.Errorf("piece prefilter: %w", err)
	}
	if len(keys) == 0 {
		keys = clusterKeys
	}

	system := `You route a user's automation request to integration clusters (each is one service
or capability area, offering the listed actions/triggers).
Given the request and a directory of clusters (one entry per cluster: "slug — Name [categories]: action labels | triggers: ..."),
return JSON: {"clusters": ["slug", ...]} listing ONLY slugs from the directory whose actions or
triggers could plausibly serve the request, MOST relevant first. Include every plausibly relevant
cluster (a later stage narrows precisely), but never pad with irrelevant ones. At most ` + itoa(max) + `.
Return {"clusters": []} if none apply.`

	user := "Request: " + prompt + "\n\nCluster directory:\n" + clusterDirectory(cat, keys)
	raw, err := planLLMWith(withLLMStage(ctx, "router"), mapModel(), 1024, routerTimeout, system, []llmMsg{{Role: "user", Content: user}})
	if err != nil {
		stage.failed(CompileEvent{})
		return nil, fmt.Errorf("cluster router: %w", err)
	}
	var out struct {
		Clusters []string `json:"clusters"`
		Pieces   []string `json:"pieces"` // tolerated: the field name used by an earlier prompt
	}
	if err := json.Unmarshal([]byte(extractJSON(raw)), &out); err != nil {
		stage.failed(CompileEvent{})
		return nil, fmt.Errorf("cluster router returned unparseable JSON: %w", err)
	}
	picked := out.Clusters
	if len(picked) == 0 {
		picked = out.Pieces
	}

	// Validate against the offered directory (not the whole catalog): the model
	// may only pick from what it was shown. A hand-written cluster's slug IS its
	// key; a piece slug maps to pieces.<slug>.
	offered := map[string]bool{}
	for _, k := range keys {
		offered[k] = true
	}
	selected, invented := validateRouterPicks(picked, offered, max)
	traceOf(ctx).update(func(t *PlanTrace) {
		t.Routed, t.RouterPicked, t.RouterInvented = selected, len(picked), invented
	})
	if len(selected) == 0 && len(picked) > 0 {
		// The model answered but named nothing in the directory it was shown.
		stage.failed(CompileEvent{})
		return nil, fmt.Errorf("cluster router picked %d cluster(s), none of them in the offered directory: %s",
			len(picked), truncateStr(strings.Join(picked, ", "), 200))
	}
	available := map[string]bool{}
	for _, k := range clusterKeys {
		available[k] = true
	}
	selected = pinNamed(selected, namedClusters(prompt, available), max)
	traceOf(ctx).update(func(t *PlanTrace) { t.Routed = selected })
	labels := make([]string, 0, len(selected))
	for _, key := range selected {
		labels = append(labels, displayCluster(cat.Clusters[key].Label))
	}
	stage.done(CompileEvent{
		Detail: fmt.Sprintf("Embeddings kept %d of %d integrations; the router picked %d", len(keys), len(clusterKeys), len(selected)),
		Items:  labels, Count: len(selected), Total: len(clusterKeys),
	})
	return selected, nil
}

// validateRouterPicks keeps the router's picks that name a cluster it was
// offered, in its order, deduplicated and capped at max. invented lists every
// pick that named no offered cluster: the model made it up (or misspelled it),
// so it is dropped. A hand-written cluster's slug IS its key; a piece slug maps
// to pieces.<slug>.
func validateRouterPicks(picked []string, offered map[string]bool, max int) (selected, invented []string) {
	seen := map[string]bool{}
	for _, slug := range picked {
		key := strings.TrimSpace(slug)
		if !offered[key] {
			key = "pieces." + strings.TrimPrefix(key, "pieces.")
		}
		if !offered[key] {
			invented = append(invented, strings.TrimSpace(slug))
			continue
		}
		if !seen[key] && len(selected) < max {
			seen[key] = true
			selected = append(selected, key)
		}
	}
	return selected, invented
}

// PieceSelectionMethods runs each cluster-selection strategy against prompt and
// returns cluster slugs keyed by method: "embeddings" (the prefilter alone) and
// "router" (the primary path, prefilter + model). It covers every non-builtin
// cluster, hand-written and pieces alike, the same universe mapPhase routes.
//
// A strategy that errors is omitted from the map and reported through errs, so
// planeval can print WHY a row is missing instead of scoring it as zero recall.
func PieceSelectionMethods(ctx context.Context, prompt string, max int) (map[string][]string, map[string]error) {
	cat := LoadCatalog()
	var clusterKeys []string
	for _, key := range cat.sortedClusters() {
		if key != "builtin" {
			clusterKeys = append(clusterKeys, key)
		}
	}
	slugs := func(keys []string) []string {
		out := make([]string, len(keys))
		for i, k := range keys {
			out[i] = strings.TrimPrefix(k, "pieces.")
		}
		return out
	}
	out := map[string][]string{}
	errs := map[string]error{}
	if top, err := prefilterPieceClusters(ctx, cat, prompt, clusterKeys, max); err != nil {
		errs["embeddings"] = err
	} else {
		out["embeddings"] = slugs(top)
	}
	if sel, err := routeClusters(ctx, cat, prompt, clusterKeys, max); err != nil {
		errs["router"] = err
	} else {
		out["router"] = slugs(sel)
	}
	return out, errs
}
