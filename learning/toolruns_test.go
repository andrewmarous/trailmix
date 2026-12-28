package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func toolRun(n int, call, result string) []Event {
	events := []Event{}
	for range n {
		role, resultRole := "assistant", "tool_result"
		switch {
		case strings.Contains(call, "function_call"):
			role, resultRole = "function_call", "function_call_output"
		case strings.Contains(call, "toolCall"):
			resultRole = "toolResult"
		}
		events = append(events, Event{role, json.RawMessage(call)}, Event{resultRole, json.RawMessage(result)})
	}
	return events
}

func say(role, text string) Event {
	b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text}})
	return Event{role, b}
}

func render(turn Turn) string {
	lines := []string{}
	for _, e := range turn.Events {
		lines = append(lines, e.Role+" "+string(e.Content))
	}
	return strings.Join(lines, "\n")
}

func TestOmitToolRunsAcrossHarnesses(t *testing.T) {
	for name, format := range map[string]struct{ call, result, narration string }{
		"pi":     {`{"content":[{"type":"text","text":"Next step."},{"type":"toolCall","id":"c","name":"bash","arguments":{"command":"SECRET"}}],"stopReason":"toolUse"}`, `{"content":[{"type":"text","text":"SECRET` + strings.Repeat("x", 500) + `"}],"toolCallId":"c","toolName":"bash"}`, "Next step."},
		"claude": {`[{"type":"text","text":"Next step."},{"type":"tool_use","id":"c","name":"Bash","input":{"command":"SECRET"}}]`, `[{"type":"tool_result","tool_use_id":"c","content":"SECRET"}]`, "Next step."},
		"codex":  {`{"type":"function_call","name":"exec","arguments":"SECRET","call_id":"c"}`, `{"type":"function_call_output","output":"SECRET","call_id":"c"}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			turn := func(n int) Turn {
				events := append([]Event{say("user", "Ship it.")}, toolRun(n, format.call, format.result)...)
				return Turn{ID: "1", Events: append(events, say("assistant", "Shipped."))}
			}
			long := render(omitToolRuns([]Turn{turn(16)})[0])
			if strings.Contains(long, "SECRET") || strings.Count(long, "[16 tool calls omitted]") != 1 {
				t.Fatalf("long run was not replaced once:\n%s", long)
			}
			for _, text := range []string{"Ship it.", "Shipped.", format.narration} {
				if !strings.Contains(long, text) {
					t.Fatalf("conversation %q was dropped:\n%s", text, long)
				}
			}
			if short := render(omitToolRuns([]Turn{turn(15)})[0]); strings.Count(short, "SECRET") != 30 {
				t.Fatalf("short run lost evidence:\n%s", short)
			}
		})
	}
}

func TestConversationSplitsToolRuns(t *testing.T) {
	call := `[{"type":"tool_use","id":"c","name":"Bash","input":{"command":"EVIDENCE"}}]`
	result := `[{"type":"tool_result","tool_use_id":"c","content":"ok"}]`
	ask := []Event{
		{"assistant", json.RawMessage(`[{"type":"tool_use","id":"q","name":"AskUserQuestion","input":{"q":"Which store?"}}]`)},
		{"tool_result", json.RawMessage(`[{"type":"tool_result","tool_use_id":"q","content":"Use SQLite."}]`)},
	}
	for name, test := range map[string]struct {
		between []Event
		omitted bool
	}{
		"user message":     {[]Event{say("user", "Stop, use the other store.")}, false},
		"long explanation": {[]Event{say("assistant", strings.Repeat("a", 401))}, false},
		"answered prompt":  {ask, false},
		"short narration":  {[]Event{say("assistant", "Still going.")}, true},
	} {
		t.Run(name, func(t *testing.T) {
			events := append(toolRun(10, call, result), test.between...)
			events = append(events, toolRun(10, call, result)...)
			got := render(omitToolRuns([]Turn{{Events: events}})[0])
			if omitted := !strings.Contains(got, "EVIDENCE"); omitted != test.omitted {
				t.Fatalf("omitted = %v:\n%s", omitted, got)
			}
		})
	}
	long := append(toolRun(16, call, result), ask...)
	got := render(omitToolRuns([]Turn{{Events: append(long, toolRun(16, call, result)...)}})[0])
	if !strings.Contains(got, "Use SQLite.") || strings.Count(got, "[16 tool calls omitted]") != 2 {
		t.Fatalf("the user's answer was lost between long runs:\n%s", got)
	}
}

// The model must not see long runs, while review progress and evidence hashes
// still cover the unfiltered source.
func TestLearningSendsFilteredTurns(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	lines := []string{`{"type":"session","version":3,"id":"p","cwd":"/work"}`,
		`{"type":"message","id":"u","timestamp":"2000-01-01T00:00:00Z","message":{"role":"user","content":"Ship it."}}`}
	parent := "u"
	for i := range 16 {
		lines = append(lines,
			fmt.Sprintf(`{"type":"message","id":"a%d","parentId":%q,"timestamp":"2000-01-01T00:00:00Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c%d","name":"bash","arguments":{"command":"RAWCALL"}}],"stopReason":"toolUse"}}`, i, parent, i),
			fmt.Sprintf(`{"type":"message","id":"r%d","parentId":"a%d","timestamp":"2000-01-01T00:00:00Z","message":{"role":"toolResult","toolCallId":"c%d","toolName":"bash","content":[{"type":"text","text":"RAWRESULT"}]}}`, i, i, i))
		parent = fmt.Sprintf("r%d", i)
	}
	lines = append(lines, fmt.Sprintf(`{"type":"message","id":"end","parentId":%q,"timestamp":"2000-01-01T00:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"Shipped."}],"stopReason":"stop"}}`, parent))
	if err := os.WriteFile(filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(input []byte) {
		t.Helper()
		if s := string(input); strings.Contains(s, "RAW") || !strings.Contains(s, "[16 tool calls omitted]") || !strings.Contains(s, "Shipped.") {
			t.Fatalf("unfiltered model input: %s", s)
		}
	}
	if status, err := RunOnce(context.Background(), c); err != nil || status.TurnsCompleted != 1 {
		t.Fatalf("%+v %v", status, err)
	}
	assertReviewed(t, c, 1)
	input, err := os.ReadFile(filepath.Join(filepath.Dir(c.Vault.Path), "input.json"))
	if err != nil {
		t.Fatal(err)
	}
	check(input)

	notes := map[string]string{"lesson.md": "# Lesson\n[Evidence](trailmix://session/pi/p?turns=1)\n"}
	dir, hashes, err := consolidationBundle(c, notes, notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	evidence, err := os.ReadFile(filepath.Join(dir, evidenceFile("trailmix://session/pi/p?turns=1")))
	if err != nil {
		t.Fatal(err)
	}
	check(evidence)
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error { return verifyEvidenceHashes(r, hashes) }); err != nil {
		t.Fatalf("filtered evidence no longer verifies: %v", err)
	}
}
