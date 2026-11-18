package main

import (
	"testing"

	"github.com/agently/api/internal/domain"
	"github.com/agently/api/internal/services"
)

// TestGoldenSetValid runs in CI: a catalog regeneration that renames a node must
// fail here rather than silently scoring as a retrieval miss.
func TestGoldenSetValid(t *testing.T) {
	cases, problems := loadGolden(services.EvalCatalog())
	for _, p := range problems {
		t.Error(p)
	}
	if len(cases) == 0 {
		t.Fatal("no golden cases loaded")
	}
}

func TestScoreCase_TracksEachStageAndPrecision(t *testing.T) {
	cat := map[string]services.EvalNode{
		"trigger.manual": {Cluster: "builtin", Kind: "trigger", Builtin: true},
		"agent.llm":      {Cluster: "builtin", Builtin: true},
		"a.keep":         {Cluster: "A", SchemaChars: 100},
		"a.unused":       {Cluster: "A", SchemaChars: 400},
		"b.lost":         {Cluster: "B"},
		"c.dropped":      {Cluster: "C"},
		"z.unsent":       {Cluster: "Z"},
	}
	c := goldenCase{Trigger: "manual", Slots: []slot{
		{Name: "kept", AnyOf: []string{"a.keep"}},
		{Name: "lostAtMap", AnyOf: []string{"b.lost"}},
		{Name: "lostAtRouter", AnyOf: []string{"c.dropped"}, Fallback: []string{"agent.llm"}},
		{Name: "think", AnyOf: []string{"agent.llm"}},
	}, Order: [][2]string{{"kept", "think"}, {"think", "kept"}}}
	tr := &services.PlanTrace{
		PrefilterRanking: []string{"A", "B", "C", "Z"}, PrefilterKept: 3,
		Routed:   []string{"A", "B"},
		Selected: []string{"a.keep", "a.unused"},
		Nodes: []domain.GraphNode{
			{Key: "t", Type: "trigger.manual"},
			{Key: "k", Type: "a.keep", DependsOn: []string{"t"}},
			{Key: "l", Type: "agent.llm", DependsOn: []string{"k"}},
			{Key: "u", Type: "z.unsent", DependsOn: []string{"l"}},
		},
	}
	s := scoreCase(c, tr, cat)

	want := []slotScore{
		{Name: "kept", Retrieval: true, PrefilterRank: 1, RouterRank: 1, InPrefilter: true, InRouter: true, InMap: true, Outcome: outcomeSatisfied},
		{Name: "lostAtMap", Retrieval: true, PrefilterRank: 2, RouterRank: 2, InPrefilter: true, InRouter: true, Outcome: outcomeMissed},
		{Name: "lostAtRouter", Retrieval: true, PrefilterRank: 3, InPrefilter: true, Outcome: outcomeFallback},
		{Name: "think", Outcome: outcomeSatisfied},
	}
	for i, w := range want {
		if s.Slots[i] != w {
			t.Errorf("slot %d = %+v, want %+v", i, s.Slots[i], w)
		}
	}
	if s.Precision == nil || *s.Precision != 0.5 || s.WastedChars != 400 {
		t.Errorf("precision %v wasted %d", s.Precision, s.WastedChars)
	}
	if len(s.UsedNotSent) != 1 || s.UsedNotSent[0] != "z.unsent" {
		t.Errorf("usedNotSent = %v", s.UsedNotSent)
	}
	if len(s.OrderFailed) != 1 || s.OrderFailed[0] != [2]string{"think", "kept"} {
		t.Errorf("orderFailed = %v", s.OrderFailed)
	}
	if s.TriggerOK == nil || !*s.TriggerOK {
		t.Error("manual trigger should pass")
	}
	if s.GoldenPass {
		t.Error("a missed slot and a failed order must fail the golden check")
	}
}
