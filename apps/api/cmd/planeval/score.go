package main

import (
	"slices"

	"github.com/agently/api/internal/services"
)

// Slot outcomes in the final graph.
const (
	outcomeSatisfied = "satisfied"
	outcomeFallback  = "fallback"
	outcomeMissed    = "missed"
)

// slotScore follows one needed capability through the pipeline. Retrieval is
// false when every any_of node is built-in: those are always in the reduce
// context, so no retrieval stage can lose them.
type slotScore struct {
	Name          string `json:"name"`
	Retrieval     bool   `json:"retrieval"`
	PrefilterRank int    `json:"prefilterRank"` // best 1-based cluster rank, 0 = absent
	RouterRank    int    `json:"routerRank"`
	InPrefilter   bool   `json:"inPrefilter"`
	InRouter      bool   `json:"inRouter"`
	InMap         bool   `json:"inMap"`
	Outcome       string `json:"outcome,omitempty"`
}

type caseScore struct {
	Slots          []slotScore `json:"slots"`
	Selected       int         `json:"selected"`
	Used           int         `json:"used"`
	Precision      *float64    `json:"precision,omitempty"` // nil when nothing was selected
	WastedChars    int         `json:"wastedChars"`
	UsedNotSent    []string    `json:"usedNotSent,omitempty"`
	RoutedClusters int         `json:"routedClusters"`
	RoutedUsed     int         `json:"routedUsed"`
	HasGraph       bool        `json:"hasGraph"`
	OrderFailed    [][2]string `json:"orderFailed,omitempty"`
	TriggerOK      *bool       `json:"triggerOk,omitempty"`
	ForbiddenUsed  []string    `json:"forbiddenUsed,omitempty"`
	GoldenPass     bool        `json:"goldenPass"`
	UnlabeledUsed  []string    `json:"unlabeledUsed,omitempty"`
}

func scoreCase(c goldenCase, t *services.PlanTrace, cat map[string]services.EvalNode) caseScore {
	s := caseScore{HasGraph: len(t.Nodes) > 0, RoutedClusters: len(t.Routed)}

	selected := map[string]bool{}
	for _, id := range t.Selected {
		selected[id] = true
	}
	kept := map[string]bool{}
	prefilterRank := map[string]int{}
	for i, k := range t.PrefilterRanking {
		prefilterRank[k] = i + 1
		if i < t.PrefilterKept {
			kept[k] = true
		}
	}
	routerRank := map[string]int{}
	for i, k := range t.Routed {
		routerRank[k] = i + 1
	}

	used := map[string]bool{}
	for _, n := range t.Nodes {
		used[n.Type] = true
	}
	better := func(cur, r int) int {
		if r > 0 && (cur == 0 || r < cur) {
			return r
		}
		return cur
	}
	labeled := map[string]bool{}
	for _, sl := range c.Slots {
		ss := slotScore{Name: sl.Name, Outcome: outcomeMissed}
		for _, id := range sl.AnyOf {
			labeled[id] = true
			if cat[id].Builtin {
				continue
			}
			ss.Retrieval = true
			cl := cat[id].Cluster
			ss.PrefilterRank = better(ss.PrefilterRank, prefilterRank[cl])
			ss.RouterRank = better(ss.RouterRank, routerRank[cl])
			ss.InPrefilter = ss.InPrefilter || kept[cl]
			ss.InRouter = ss.InRouter || routerRank[cl] > 0
			ss.InMap = ss.InMap || selected[id]
		}
		for _, id := range sl.Fallback {
			labeled[id] = true
		}
		if slices.ContainsFunc(sl.Fallback, func(id string) bool { return used[id] }) {
			ss.Outcome = outcomeFallback
		}
		if slices.ContainsFunc(sl.AnyOf, func(id string) bool { return used[id] }) {
			ss.Outcome = outcomeSatisfied
		}
		if !s.HasGraph {
			ss.Outcome = ""
		}
		s.Slots = append(s.Slots, ss)
	}

	// Precision over non-builtin nodes only: built-ins are not retrieved.
	seen := map[string]bool{}
	for _, n := range t.Nodes {
		if cat[n.Type].Builtin || seen[n.Type] {
			continue
		}
		seen[n.Type] = true
		s.Used++
		if !labeled[n.Type] {
			s.UnlabeledUsed = append(s.UnlabeledUsed, n.Type)
		}
		if !selected[n.Type] {
			s.UsedNotSent = append(s.UsedNotSent, n.Type)
		}
	}
	s.Selected = len(t.Selected)
	if s.HasGraph && s.Selected > 0 {
		hit := 0
		for _, id := range t.Selected {
			if seen[id] {
				hit++
			} else {
				s.WastedChars += cat[id].SchemaChars
			}
		}
		p := float64(hit) / float64(s.Selected)
		s.Precision = &p
	}
	usedClusters := map[string]bool{}
	for id := range seen {
		usedClusters[cat[id].Cluster] = true
	}
	for _, k := range t.Routed {
		if usedClusters[k] {
			s.RoutedUsed++
		}
	}
	if s.HasGraph {
		gradeGraph(c, t, cat, used, &s)
	}
	return s
}

// gradeGraph applies the deterministic graph checks. Ordering is reachability,
// not exact edges: many shapes of graph are correct.
func gradeGraph(c goldenCase, t *services.PlanTrace, cat map[string]services.EvalNode, used map[string]bool, s *caseScore) {
	for _, id := range c.Forbid {
		if used[id] {
			s.ForbiddenUsed = append(s.ForbiddenUsed, id)
		}
	}
	bySlot := map[string]map[string]bool{}
	for _, sl := range c.Slots {
		types := map[string]bool{}
		for _, id := range append(append([]string{}, sl.AnyOf...), sl.Fallback...) {
			types[id] = true
		}
		keys := map[string]bool{}
		for _, n := range t.Nodes {
			if types[n.Type] {
				keys[n.Key] = true
			}
		}
		bySlot[sl.Name] = keys
	}
	deps := map[string][]string{}
	for _, n := range t.Nodes {
		deps[n.Key] = n.DependsOn
	}
	var upstream func(key string, into map[string]bool)
	upstream = func(key string, into map[string]bool) {
		for _, d := range deps[key] {
			if !into[d] {
				into[d] = true
				upstream(d, into)
			}
		}
	}
	for _, o := range c.Order {
		ok := false
		for b := range bySlot[o[1]] {
			above := map[string]bool{}
			upstream(b, above)
			for a := range bySlot[o[0]] {
				ok = ok || above[a]
			}
		}
		if !ok {
			s.OrderFailed = append(s.OrderFailed, o)
		}
	}
	if c.Trigger != "any" {
		ok := false
		for _, n := range t.Nodes {
			if cat[n.Type].Kind != "trigger" {
				continue
			}
			kind := "event"
			switch n.Type {
			case "trigger.manual":
				kind = "manual"
			case "trigger.schedule":
				kind = "schedule"
			}
			ok = ok || kind == c.Trigger || (c.Trigger == "event" && kind == "schedule")
		}
		s.TriggerOK = &ok
	}
	s.GoldenPass = len(s.OrderFailed) == 0 && len(s.ForbiddenUsed) == 0 && (s.TriggerOK == nil || *s.TriggerOK)
	for _, ss := range s.Slots {
		s.GoldenPass = s.GoldenPass && ss.Outcome != outcomeMissed
	}
}
