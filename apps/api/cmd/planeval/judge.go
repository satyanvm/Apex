package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/agently/api/internal/services"
)

const judgeSystem = `You grade an automation workflow graph against the user's request. The graph was
written by another model. It already passed structural validation; your job is whether it would
actually do what the user asked.

List every distinct requirement stated or clearly implied by the request, and decide each.
Then decide:
- trigger_correct: it starts the way the request implies (on a schedule, on an event, or on demand).
  Polling on a schedule is an acceptable way to react to an event when no event trigger is used.
- data_flows: each step receives what it needs from earlier steps through real references, and the
  final output actually carries the result. Literal placeholder text where data should flow is a failure.
- fields_valid: every {{outputs.key.field}} reference names a field the upstream node's schema lists.
- minimal: no node is pointless for this request. Extra reasoning steps that serve the request are fine.
Do not penalise missing credentials or user-specific values such as channel names left as run inputs.
{{input.x}} takes its value from DEFAULT INPUT. A value the request states, placed there and referenced
through {{input.x}}, counts as configured; it fails only when the default is missing or wrong.

Return JSON: {"requirements":[{"requirement":"...","met":true,"why":"..."}],"trigger_correct":true,
"data_flows":true,"fields_valid":true,"minimal":true,"summary":"one sentence"}`

type judgeResult struct {
	Requirements []struct {
		Requirement string `json:"requirement"`
		Met         bool   `json:"met"`
		Why         string `json:"why"`
	} `json:"requirements"`
	TriggerCorrect bool   `json:"trigger_correct"`
	DataFlows      bool   `json:"data_flows"`
	FieldsValid    bool   `json:"fields_valid"`
	Minimal        bool   `json:"minimal"`
	Overall        string `json:"overall"`
	Summary        string `json:"summary"`
	Error          string `json:"error,omitempty"`
}

func judge(ctx context.Context, model string, c goldenCase, t *services.PlanTrace, cat map[string]services.EvalNode) *judgeResult {
	type node struct {
		Key       string         `json:"key"`
		Type      string         `json:"type"`
		Name      string         `json:"name"`
		DependsOn []string       `json:"dependsOn,omitempty"`
		Config    map[string]any `json:"config,omitempty"`
	}
	nodes := make([]node, 0, len(t.Nodes))
	types := map[string]bool{}
	for _, n := range t.Nodes {
		nodes = append(nodes, node{n.Key, n.Type, n.Name, n.DependsOn, n.Config})
		types[n.Type] = true
	}
	graph, _ := json.MarshalIndent(nodes, "", " ")
	ids := make([]string, 0, len(types))
	for id := range types {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var schemas strings.Builder
	for _, id := range ids {
		schemas.WriteString(cat[id].Schema + "\n")
	}
	schedule := "none"
	if t.Schedule != nil {
		schedule = *t.Schedule
	}
	defaults, _ := json.MarshalIndent(t.DefaultInput, "", " ")
	user := fmt.Sprintf("REQUEST:\n%s\n\nSCHEDULE: %s\n\nDEFAULT INPUT:\n%s\n\nGRAPH:\n%s\n\nSCHEMAS OF THE NODE TYPES USED:\n%s", c.Prompt, schedule, defaults, graph, schemas.String())
	raw, err := services.EvalLLM(ctx, model, 4096, 180*time.Second, judgeSystem, user)
	if err != nil {
		return &judgeResult{Error: err.Error()}
	}
	var out judgeResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return &judgeResult{Error: "unparseable judge output: " + err.Error()}
	}
	out.Overall = out.verdict()
	return &out
}

// verdict is computed here rather than asked of the model, which in the first
// baseline failed graphs for minimal alone and passed one with an unmet
// requirement. minimal is reported but never fails a graph.
func (j *judgeResult) verdict() string {
	if len(j.Requirements) == 0 || !j.TriggerCorrect || !j.DataFlows || !j.FieldsValid {
		return "fail"
	}
	for _, r := range j.Requirements {
		if !r.Met {
			return "fail"
		}
	}
	return "pass"
}
