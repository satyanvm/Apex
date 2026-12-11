package main

import (
	"fmt"
	"sort"
	"strings"
)

type scored struct {
	Case goldenCase
	Res  *result
}

// stageRow is one stage's recall: cumulative over all retrieval slots, and
// conditional on the slot having survived the stage before.
type stageRow struct {
	Stage     string `json:"stage"`
	Survived  int    `json:"survived"`
	Total     int    `json:"total"`
	EnteredAt int    `json:"entered"`
}

type summary struct {
	Mode           string             `json:"mode"` // prefilter, retrieval or all
	Answered       int                `json:"answered"`
	Errored        int                `json:"errored"`
	Stages         []stageRow         `json:"stages"`
	PrefilterAtK   map[string]int     `json:"prefilterAtK"`
	RouterAtK      map[string]int     `json:"routerAtK"`
	RetrievalSlots int                `json:"retrievalSlots"`
	ByTag          map[string][2]int  `json:"mapRecallByTag"`
	SelectedP50    int                `json:"selectedP50"`
	SelectedP90    int                `json:"selectedP90"`
	PrecisionP50   float64            `json:"precisionP50"`
	PrecisionMean  float64            `json:"precisionMean"`
	WastedTokP50   int                `json:"wastedTokensP50"`
	WastedTokP90   int                `json:"wastedTokensP90"`
	RoutedP50      int                `json:"routedP50"`
	RoutedUsedFrac float64            `json:"routedUsedFraction"`
	UsedNotSent    int                `json:"usedNotSent"`
	Graphs         int                `json:"graphs"`
	GoldenPass     int                `json:"goldenPass"`
	Satisfied      int                `json:"slotsSatisfied"`
	Fallback       int                `json:"slotsFallback"`
	Missed         int                `json:"slotsMissed"`
	RepairRate     float64            `json:"repairRate"`
	Sectioned      int                `json:"sectioned"`
	Judged         int                `json:"judged"`
	JudgePass      int                `json:"judgePass"`
	CostByStage    map[string]float64 `json:"costByStage"`
	// Made-up picks: names the model returned that were not in what it was shown.
	RouterPicked       int `json:"routerPicked"`
	RouterInvented     int `json:"routerInvented"`
	RouterInventedCase int `json:"routerInventedCases"`
	MapPicked          int `json:"mapPicked"`
	MapInvented        int `json:"mapInvented"`
	MapInventedCase    int `json:"mapInventedCases"`
	// Prompt split: cases where it ran, and where it had enough steps to be used.
	SplitRan     int `json:"splitRan"`
	SplitUsed    int `json:"splitUsed"`
	SplitStepP50 int `json:"splitStepsP50"`
}

var (
	prefilterKs = []int{10, 25, 50, 75, 100, 150, 200}
	routerKs    = []int{2, 4, 8, 12, 16}
)

func summarize(done []scored, mode string) summary {
	s := summary{PrefilterAtK: map[string]int{}, RouterAtK: map[string]int{}, ByTag: map[string][2]int{}, CostByStage: map[string]float64{}}
	var pre, rtr, mp, fin, finFromMap int
	var selected, wasted, routed, splitSteps []int
	var precisions []float64
	routedTotal, routedUsed, repaired := 0, 0, 0
	for _, d := range done {
		tr := d.Res.Trace
		for _, c := range tr.Calls {
			s.CostByStage[c.Stage] += callCost(c)
		}
		// Counted on errored cases too: an invented pick can be why a case errored.
		s.RouterPicked += tr.RouterPicked
		s.RouterInvented += len(tr.RouterInvented)
		if len(tr.RouterInvented) > 0 {
			s.RouterInventedCase++
		}
		s.MapPicked += tr.MapPicked
		mapInv := 0
		for _, ids := range tr.MapInvented {
			mapInv += len(ids)
		}
		s.MapInvented += mapInv
		if mapInv > 0 {
			s.MapInventedCase++
		}
		if len(tr.SplitSteps) > 0 {
			s.SplitRan++
			splitSteps = append(splitSteps, len(tr.SplitSteps))
			if tr.SplitUsed {
				s.SplitUsed++
			}
		}
		if d.Res.Error != "" || d.Res.Score == nil {
			s.Errored++
			continue
		}
		s.Answered++
		sc := d.Res.Score
		for _, sl := range sc.Slots {
			switch sl.Outcome {
			case outcomeSatisfied:
				s.Satisfied++
			case outcomeFallback:
				s.Fallback++
			case outcomeMissed:
				s.Missed++
			}
			if !sl.Retrieval {
				continue
			}
			s.RetrievalSlots++
			if sl.InPrefilter {
				pre++
			}
			if sl.InPrefilter && sl.InRouter {
				rtr++
			}
			if sl.InPrefilter && sl.InRouter && sl.InMap {
				mp++
			}
			if sl.Outcome == outcomeSatisfied {
				fin++
				if sl.InMap {
					finFromMap++
				}
			}
			for _, k := range prefilterKs {
				if sl.PrefilterRank > 0 && sl.PrefilterRank <= k {
					s.PrefilterAtK[fmt.Sprint(k)]++
				}
			}
			for _, k := range routerKs {
				if sl.RouterRank > 0 && sl.RouterRank <= k {
					s.RouterAtK[fmt.Sprint(k)]++
				}
			}
			for _, tag := range d.Case.Tags {
				v := s.ByTag[tag]
				v[1]++
				if sl.InMap {
					v[0]++
				}
				s.ByTag[tag] = v
			}
		}
		selected = append(selected, sc.Selected)
		routed = append(routed, sc.RoutedClusters)
		wasted = append(wasted, sc.WastedChars/4)
		if sc.Precision != nil {
			precisions = append(precisions, *sc.Precision)
		}
		if sc.HasGraph {
			s.Graphs++
			routedTotal += sc.RoutedClusters
			routedUsed += sc.RoutedUsed
			s.UsedNotSent += len(sc.UsedNotSent)
			if sc.GoldenPass {
				s.GoldenPass++
			}
			if d.Res.Trace.RepairRounds > 0 {
				repaired++
			}
			if d.Res.Trace.Sectioned {
				s.Sectioned++
			}
		}
		if j := d.Res.Judge; j != nil && j.Error == "" {
			s.Judged++
			if j.Overall == "pass" {
				s.JudgePass++
			}
		}
	}
	n := s.RetrievalSlots
	s.Mode = mode
	s.Stages = []stageRow{{"prefilter", pre, n, n}}
	if mode != "prefilter" {
		s.Stages = append(s.Stages, stageRow{"router", rtr, n, pre}, stageRow{"map", mp, n, rtr})
	}
	if mode == "all" {
		s.Stages = append(s.Stages, stageRow{"final graph", fin, n, mp})
		_ = finFromMap
	}
	s.SelectedP50, s.SelectedP90 = pct(selected, 50), pct(selected, 90)
	s.WastedTokP50, s.WastedTokP90 = pct(wasted, 50), pct(wasted, 90)
	s.RoutedP50 = pct(routed, 50)
	s.SplitStepP50 = pct(splitSteps, 50)
	if len(precisions) > 0 {
		sort.Float64s(precisions)
		s.PrecisionP50 = precisions[len(precisions)/2]
		for _, p := range precisions {
			s.PrecisionMean += p / float64(len(precisions))
		}
	}
	if routedTotal > 0 {
		s.RoutedUsedFrac = float64(routedUsed) / float64(routedTotal)
	}
	if s.Graphs > 0 {
		s.RepairRate = float64(repaired) / float64(s.Graphs)
	}
	return s
}

func pct(v []int, p int) int {
	if len(v) == 0 {
		return 0
	}
	c := append([]int{}, v...)
	sort.Ints(c)
	return c[(len(c)-1)*p/100]
}

func rate(a, b int) string {
	if b == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", a, b, 100*float64(a)/float64(b))
}

func printSummary(id string, s summary, spent float64, stopped bool) {
	fmt.Printf("\n=== run %s ===\nanswered %d, errored %d, cost $%.3f", id, s.Answered, s.Errored, spent)
	if stopped {
		fmt.Print("  [STOPPED EARLY: budget reached]")
	}
	fmt.Println("\n\nnode-level recall (slots that need retrieval):")
	fmt.Printf("  %-12s %-22s %s\n", "stage", "cumulative", "conditional on previous stage")
	for _, r := range s.Stages {
		fmt.Printf("  %-12s %-22s %s\n", r.Stage, rate(r.Survived, r.Total), rate(r.Survived, r.EnteredAt))
	}
	fmt.Println("\nprefilter recall@k (best cluster rank):")
	for _, k := range prefilterKs {
		fmt.Printf("  k=%-4d %s\n", k, rate(s.PrefilterAtK[fmt.Sprint(k)], s.RetrievalSlots))
	}
	cases := s.Answered + s.Errored
	if s.Mode == "prefilter" {
		if s.SplitRan > 0 {
			fmt.Printf("prompt split: ran in %d cases, steps p50=%d, used (enough steps) in %s\n", s.SplitRan, s.SplitStepP50, rate(s.SplitUsed, s.SplitRan))
		}
		return
	}
	fmt.Println("router recall@k (router's own order):")
	for _, k := range routerKs {
		fmt.Printf("  k=%-4d %s\n", k, rate(s.RouterAtK[fmt.Sprint(k)], s.RetrievalSlots))
	}
	tags := make([]string, 0, len(s.ByTag))
	for t := range s.ByTag {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	fmt.Println("recall after map, by tag:")
	for _, t := range tags {
		fmt.Printf("  %-14s %s\n", t, rate(s.ByTag[t][0], s.ByTag[t][1]))
	}
	fmt.Println("\nmade-up picks (named, but not in what the model was shown; dropped):")
	fmt.Printf("  router  %s of slugs, in %s of cases\n", rate(s.RouterInvented, s.RouterPicked), rate(s.RouterInventedCase, cases))
	fmt.Printf("  map     %s of ids,   in %s of cases\n", rate(s.MapInvented, s.MapPicked), rate(s.MapInventedCase, cases))
	if s.SplitRan > 0 {
		fmt.Printf("prompt split: ran in %d cases, steps p50=%d, used (enough steps) in %s\n", s.SplitRan, s.SplitStepP50, rate(s.SplitUsed, s.SplitRan))
	}

	fmt.Printf("\nreduce context: nodes sent p50=%d p90=%d, clusters routed p50=%d\n", s.SelectedP50, s.SelectedP90, s.RoutedP50)
	if s.Graphs == 0 {
		return
	}
	fmt.Printf("precision: median %.1f%%, mean %.1f%%; unused schema tokens p50=%d p90=%d\n", 100*s.PrecisionP50, 100*s.PrecisionMean, s.WastedTokP50, s.WastedTokP90)
	fmt.Printf("routed clusters that ended up used: %.1f%%\n", 100*s.RoutedUsedFrac)
	fmt.Printf("node types used without being sent: %d\n", s.UsedNotSent)
	fmt.Printf("\ngraphs: %d, needing repair %.1f%%, sectioned %d\n", s.Graphs, 100*s.RepairRate, s.Sectioned)
	fmt.Printf("slots: satisfied %d, by fallback %d, missed %d\n", s.Satisfied, s.Fallback, s.Missed)
	fmt.Printf("golden checks passed: %s\n", rate(s.GoldenPass, s.Graphs))
	fmt.Printf("judge passed: %s\n", rate(s.JudgePass, s.Judged))
	stages := make([]string, 0, len(s.CostByStage))
	for st := range s.CostByStage {
		stages = append(stages, st)
	}
	sort.Strings(stages)
	var parts []string
	for _, st := range stages {
		parts = append(parts, fmt.Sprintf("%s $%.3f", st, s.CostByStage[st]))
	}
	fmt.Println("cost by stage: " + strings.Join(parts, ", "))
}

func printMisses(done []scored) {
	fmt.Println("\nmisses:")
	for _, d := range done {
		if inv := d.Res.Trace.RouterInvented; len(inv) > 0 {
			fmt.Printf("  %-28s router made up: %s\n", d.Case.ID, truncate(strings.Join(inv, ", "), 200))
		}
		for cl, ids := range d.Res.Trace.MapInvented {
			fmt.Printf("  %-28s map (%s) made up: %s\n", d.Case.ID, cl, truncate(strings.Join(ids, ", "), 200))
		}
		if d.Res.Error != "" {
			fmt.Printf("  %s: ERROR %s\n", d.Case.ID, truncate(d.Res.Error, 300))
			continue
		}
		for _, sl := range d.Res.Score.Slots {
			if !sl.Retrieval || (sl.InMap && sl.Outcome != outcomeMissed) {
				continue
			}
			at := "prefilter"
			switch {
			case sl.InMap:
				at = "reduce"
			case sl.InRouter:
				at = "map"
			case sl.InPrefilter:
				at = "router"
			}
			fmt.Printf("  %-28s %-10s lost at %-9s (prefilter rank %d)\n", d.Case.ID, sl.Name, at, sl.PrefilterRank)
		}
		if j := d.Res.Judge; j != nil && j.Overall != "pass" {
			fmt.Printf("  %-28s judge: %s\n", d.Case.ID, truncate(j.Summary+j.Error, 220))
		}
	}
}
