package services

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/agently/api/internal/domain"
)

// A missing provider must be visible to the caller. Structural validation, layout
// and routing logic remain pure and are tested directly.
//
// These replace two tests that asserted the OPPOSITE: that a keyless CompilePrompt
// still returned a valid runnable graph. It did — a fixed trigger→research→report
// shape — and that was the bug, not the feature.

func TestCompilePrompt_MissingKeyNamesTheKey(t *testing.T) {
	// The one credential must name ITSELF, so an operator learns what is missing
	// rather than "compilation failed".
	t.Setenv("GEMINI_API_KEY", "")
	_, err := CompilePrompt(context.Background(),
		"Every morning research the latest AI papers and email me at me@example.com", "", "", "")
	if err == nil {
		t.Fatal("GEMINI_API_KEY unset: expected an error, got a compiled plan")
	}
	if !strings.Contains(err.Error(), "GEMINI_API_KEY") {
		t.Fatalf("GEMINI_API_KEY unset: error must name it, got %v", err)
	}
}

func TestCompilePrompt_FailuresAreNotCached(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	const prompt = "keep me informed"
	if _, err := CompilePrompt(context.Background(), prompt, "My Flow", "", ""); err == nil {
		t.Fatal("expected a configuration error")
	}
	// A transient failure must not pin itself to the prompt: the same prompt has
	// to be retried for real once the key is set, not served from cache.
	planCache.Lock()
	_, cached := planCache.m[prompt+"\x00My Flow\x00\x00"]
	planCache.Unlock()
	if cached {
		t.Fatal("a failed compile must not populate the plan cache")
	}
}

func TestLoadCatalog_HasBuiltinsAndIntegrations(t *testing.T) {
	cat := LoadCatalog()
	for _, id := range []string{"trigger.manual", "agent.llm", "tool.http", "logic.loop", "output.report"} {
		if _, ok := cat.ByID[id]; !ok {
			t.Errorf("builtin %q missing from catalog", id)
		}
	}
	// The generated catalog should be present in the repo checkout; tolerate a
	// stripped deployment (builtin-only) but require builtins either way.
	if len(cat.ByID) < 15 {
		t.Fatalf("catalog too small: %d types", len(cat.ByID))
	}
}

func TestValidateGraph_CatchesStructuralErrors(t *testing.T) {
	cat := LoadCatalog()
	nodes := []domain.GraphNode{
		{Key: "a", Type: "agent.llm", Config: map[string]any{"prompt": "x"}, DependsOn: []string{"b"}},
		{Key: "b", Type: "agent.llm", Config: map[string]any{"prompt": "x"}, DependsOn: []string{"a"}},
		{Key: "b", Type: "nope.unknown", DependsOn: []string{"ghost"}},
	}
	errs := validateGraph(nodes, cat)
	joined := strings.Join(errs, "\n")
	for _, want := range []string{"duplicate node key: b", "unknown type", "unknown node 'ghost'", "cycle detected"} {
		if !strings.Contains(joined, want) {
			t.Errorf("validation missing %q in:\n%s", want, joined)
		}
	}

	valid := []domain.GraphNode{
		{Key: "t", Type: "trigger.manual", Config: map[string]any{}},
		{Key: "r", Type: "agent.llm", Config: map[string]any{"prompt": "go"}, DependsOn: []string{"t"}},
	}
	if errs := validateGraph(valid, cat); len(errs) != 0 {
		t.Errorf("valid graph rejected: %v", errs)
	}
}

func TestValidateGraph_RequiredConfig(t *testing.T) {
	cat := LoadCatalog()
	nodes := []domain.GraphNode{
		{Key: "a", Type: "agent.llm", Config: map[string]any{}}, // prompt is required
	}
	errs := validateGraph(nodes, cat)
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, " "), "required config 'prompt'") {
		t.Errorf("missing required config not caught: %v", errs)
	}
}

func TestLayoutGraph_DepthColumns(t *testing.T) {
	nodes := layoutGraph([]domain.GraphNode{
		{Key: "t", Type: "trigger.manual"},
		{Key: "a", DependsOn: []string{"t"}},
		{Key: "b", DependsOn: []string{"t"}},
		{Key: "join", DependsOn: []string{"a", "b"}},
	})
	byKey := map[string]domain.GraphNode{}
	for _, n := range nodes {
		byKey[n.Key] = n
	}
	if byKey["t"].Col != 0 || byKey["a"].Col != 1 || byKey["b"].Col != 1 || byKey["join"].Col != 2 {
		t.Errorf("cols wrong: t=%d a=%d b=%d join=%d",
			byKey["t"].Col, byKey["a"].Col, byKey["b"].Col, byKey["join"].Col)
	}
	if byKey["a"].Row == byKey["b"].Row {
		t.Errorf("parallel nodes share a row: %d", byKey["a"].Row)
	}
}

func TestServicesOf_SkipsBuiltins(t *testing.T) {
	got := servicesOf([]domain.GraphNode{
		{Key: "t", Type: "trigger.manual"},
		{Key: "s", Type: "slack.webhookPost"},
		{Key: "g", Type: "github.getRepo"},
		{Key: "g2", Type: "github.listIssues"},
		{Key: "o", Type: "output.report"},
	})
	want := []string{"github", "slack"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("servicesOf = %v, want %v", got, want)
	}
}

func TestPruneUnusedInputDropsInputsNoNodeUses(t *testing.T) {
	p := Plan{
		DefaultInput: map[string]any{
			"topic": "AI agents", "email": "", "chat_id": "", "slackWebhook": "https://hooks.slack.com/services/xxxx",
			"emailRecipient": "x@org.com", "chat": "",
		},
		Nodes: []domain.GraphNode{
			{Key: "send", Type: "telegram.sendMessage", Config: map[string]any{"chatId": "{{input.chat_id}}", "text": "hi"}},
		},
	}
	pruneUnusedInput(&p)
	if len(p.DefaultInput) != 1 || p.DefaultInput["chat_id"] == nil {
		t.Fatalf("defaultInput = %v, want only chat_id", p.DefaultInput)
	}

	// topic and email are kept when a node actually references them.
	p2 := Plan{
		DefaultInput: map[string]any{"topic": "AI", "email": "me@example.com", "unused": "x"},
		Nodes: []domain.GraphNode{
			{Key: "r", Type: "agent.llm", Config: map[string]any{"prompt": "Research {{input.topic}}"}},
			{Key: "e", Type: "output.email", Config: map[string]any{"to": "{{input.email}}"}},
		},
	}
	pruneUnusedInput(&p2)
	if len(p2.DefaultInput) != 2 || p2.DefaultInput["topic"] != "AI" || p2.DefaultInput["email"] != "me@example.com" {
		t.Fatalf("defaultInput = %v, want topic and email", p2.DefaultInput)
	}
}

func TestScheduleProblems(t *testing.T) {
	manual := []domain.GraphNode{{Key: "start", Type: "trigger.manual", Config: map[string]any{}}}
	schedNoCron := []domain.GraphNode{{Key: "start", Type: "trigger.schedule", Config: map[string]any{}}}
	schedWithCron := []domain.GraphNode{{Key: "start", Type: "trigger.schedule", Config: map[string]any{"cron": "weekly mon 09:00"}}}
	schedBadCron := []domain.GraphNode{{Key: "start", Type: "trigger.schedule", Config: map[string]any{"cron": "every blue moon"}}}

	if got, errs := scheduleProblems(manual, ""); len(errs) != 0 || got != "" {
		t.Fatalf("manual + empty schedule: got %q, errs=%v", got, errs)
	}
	if _, errs := scheduleProblems(manual, "daily 09:00"); len(errs) == 0 {
		t.Fatal("manual trigger with non-empty schedule must fail validation")
	}
	if got, errs := scheduleProblems(schedNoCron, "daily 09:00"); len(errs) != 0 || got != "daily 09:00" {
		t.Fatalf("trigger.schedule + valid top schedule: got %q, errs=%v", got, errs)
	}
	if got, errs := scheduleProblems(schedWithCron, ""); len(errs) != 0 || got != "weekly mon 09:00" {
		t.Fatalf("trigger.schedule + config.cron must adopt cron: got %q, errs=%v", got, errs)
	}
	if _, errs := scheduleProblems(schedNoCron, ""); len(errs) == 0 {
		t.Fatal("trigger.schedule without any schedule must fail validation")
	}
	if _, errs := scheduleProblems(schedNoCron, "every so often"); len(errs) == 0 {
		t.Fatal("invalid top-level schedule must fail validation")
	}
	if _, errs := scheduleProblems(schedBadCron, ""); len(errs) == 0 {
		t.Fatal("invalid trigger config.cron must fail validation")
	}
}

func TestAuthorGraphSingle_ScheduleRepairedAndNotInferredFromPrompt(t *testing.T) {
	calls := 0
	useModel(t, func(_ context.Context, _ string, _ int, _ time.Duration, _ string, msgs []llmMsg) (string, error) {
		calls++
		if calls == 1 {
			// First try returns a manual trigger with a stray schedule; validator must reject it.
			return `{"name":"After Hours Reply","description":"Auto reply","schedule":"daily 17:00","defaultInput":{},
				"nodes":[
					{"key":"start","type":"trigger.manual","config":{}},
					{"key":"reply","type":"agent.llm","dependsOn":["start"],"config":{"prompt":"Reply politely"}},
					{"key":"out","type":"output.report","dependsOn":["reply"],"config":{"title":"Reply"}}
				]}`, nil
		}
		if !strings.Contains(msgs[len(msgs)-1].Content, "trigger.schedule") {
			t.Fatalf("expected schedule mismatch complaint in repair message, got: %s", msgs[len(msgs)-1].Content)
		}
		return `{"name":"After Hours Reply","description":"Auto reply","schedule":"","defaultInput":{},
			"nodes":[
				{"key":"start","type":"trigger.manual","config":{}},
				{"key":"reply","type":"agent.llm","dependsOn":["start"],"config":{"prompt":"Reply politely"}},
				{"key":"out","type":"output.report","dependsOn":["reply"],"config":{"title":"Reply"}}
			]}`, nil
	})

	p := newPlan()
	prompt := "When someone writes after 5pm before Friday, reply that we will answer in the morning"
	nodes, err := authorGraphSingle(context.Background(), LoadCatalog(), "system", prompt, &p)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(nodes) != 3 {
		t.Fatalf("got %d nodes in %d calls, want 3 in 2", len(nodes), calls)
	}
	if p.Schedule != nil {
		t.Fatalf("expected nil schedule, got %q", *p.Schedule)
	}
	if len(p.DefaultInput) != 0 {
		t.Fatalf("expected empty defaultInput, got %v", p.DefaultInput)
	}
}
