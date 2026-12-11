package services

import (
	"reflect"
	"testing"
)

func TestInterleaveRankings_RoundRobinDedup(t *testing.T) {
	whole := []string{"slack", "sheets", "gmail", "sms"}
	step1 := []string{"sheets", "airtable"}
	step2 := []string{"sms", "slack", "twilio"}

	got := interleaveRankings([][]string{whole, step1, step2}, 0)
	// depth 0: slack, sheets, sms; depth 1: (sheets dup), airtable, (slack dup);
	// depth 2: gmail, twilio; depth 3: (sms dup).
	want := []string{"slack", "sheets", "sms", "airtable", "gmail", "twilio"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestInterleaveRankings_StepRankedLowByWholePromptSurvives(t *testing.T) {
	// The whole prompt ranks "sms" last; the step that asks for it ranks it first.
	whole := []string{"a", "b", "c", "d", "e", "sms"}
	step := []string{"sms", "a"}
	got := interleaveRankings([][]string{whole, step}, 3)
	want := []string{"a", "sms", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseSplitSteps(t *testing.T) {
	raw := "```json\n{\"steps\": [\" Trigger on new Shopify order \", \"\", \"send an SMS text message\", \"Send an SMS text message\"]}\n```"
	got, err := parseSplitSteps(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Trigger on new Shopify order", "send an SMS text message"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if _, err := parseSplitSteps("not json"); err == nil {
		t.Fatal("expected an error for unparseable output")
	}
}

func TestParseSplitSteps_Capped(t *testing.T) {
	raw := `{"steps":["1","2","3","4","5","6","7","8","9","10","11","12","13","14"]}`
	got, err := parseSplitSteps(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != splitMaxSteps {
		t.Fatalf("got %d steps, want %d", len(got), splitMaxSteps)
	}
}

func TestSplitFlag(t *testing.T) {
	t.Setenv("PLANNER_SPLIT", "")
	if splitEnabled() {
		t.Fatal("split must default to off")
	}
	t.Setenv("PLANNER_SPLIT", "on")
	if !splitEnabled() {
		t.Fatal("PLANNER_SPLIT=on must enable the split")
	}
	t.Setenv("PLANNER_SPLIT_MIN_STEPS", "")
	if splitMinSteps() != 1 {
		t.Fatalf("default min steps = %d, want 1", splitMinSteps())
	}
}

func TestValidateRouterPicks(t *testing.T) {
	offered := map[string]bool{"pieces.slack": true, "pieces.twilio": true, "communication": true}
	picked := []string{"slack", "sheets-pro", "communication", "pieces.twilio", "slack", "made-up"}

	sel, inv := validateRouterPicks(picked, offered, 2)
	if want := []string{"pieces.slack", "communication"}; !reflect.DeepEqual(sel, want) {
		t.Fatalf("selected %v, want %v", sel, want)
	}
	// Invented picks are counted even past the cap.
	if want := []string{"sheets-pro", "made-up"}; !reflect.DeepEqual(inv, want) {
		t.Fatalf("invented %v, want %v", inv, want)
	}
}
