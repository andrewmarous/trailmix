package learning

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const claudeSession = "11111111-2222-3333-4444-555555555555"

// claudeRecord builds a Claude Code transcript record. parent "" means null.
func claudeRecord(uuid, parent string, fields map[string]any) string {
	record := map[string]any{"uuid": uuid, "sessionId": claudeSession, "cwd": "/work/oz", "version": "2.1.347"}
	if parent == "" {
		record["parentUuid"] = nil
	} else {
		record["parentUuid"] = parent
	}
	for k, v := range fields {
		record[k] = v
	}
	b, _ := json.Marshal(record)
	return string(b)
}
func claudeUser(uuid, parent string, content any, extra ...string) string {
	fields := map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
	for _, flag := range extra {
		fields[flag] = true
	}
	return claudeRecord(uuid, parent, fields)
}
func claudeAssistant(uuid, parent, messageID, stop string, blocks ...map[string]any) string {
	return claudeRecord(uuid, parent, map[string]any{"type": "assistant", "message": map[string]any{"id": messageID, "role": "assistant", "stop_reason": stop, "content": blocks}})
}
func claudeResult(uuid, parent, source, toolID string, content any) string {
	return claudeRecord(uuid, parent, map[string]any{"type": "user", "sourceToolAssistantUUID": source,
		"message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": toolID, "content": content}}}})
}
func claudeDone(uuid, parent string) string {
	return claudeRecord(uuid, parent, map[string]any{"type": "system", "subtype": "turn_duration"})
}
func textBlock(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
func toolUse(id string) map[string]any {
	return map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "ls"}}
}

func claudeLines() []string {
	return []string{
		`{"type":"permission-mode","permissionMode":"default","sessionId":"` + claudeSession + `"}`,
		// A local slash command never starts a completed turn.
		claudeUser("c1", "", "<local-command-caveat>Caveat</local-command-caveat>", "isMeta"),
		claudeUser("c2", "c1", "<command-name>/effort</command-name>"),
		claudeUser("c3", "c2", "<local-command-stdout>Set effort</local-command-stdout>"),
		// Turn 1: parallel tool calls split one message into sibling records,
		// then a Stop hook continues the turn after end_turn.
		claudeUser("u1", "c3", "first request"),
		claudeAssistant("a1", "u1", "m1", "tool_use", map[string]any{"type": "thinking", "thinking": "private-reasoning"}),
		claudeAssistant("a2", "a1", "m1", "tool_use", toolUse("t1")),
		claudeAssistant("a3", "a2", "m1", "tool_use", toolUse("t2")),
		claudeResult("r1", "a2", "a2", "t1", "first-result"),
		claudeResult("r2", "a3", "a3", "t2", []any{textBlock("second-result"), map[string]any{"type": "image", "source": map[string]any{"data": "binary-image"}}}),
		claudeAssistant("a4", "r1", "m2", "end_turn", textBlock("hook stopped me")),
		claudeUser("h1", "a4", "Stop hook feedback: keep going", "isMeta"),
		claudeAssistant("a5", "h1", "m3", "end_turn", textBlock("first answer")),
		claudeDone("d1", "a5"),
		// An automated notification turn is excluded.
		claudeUser("n1", "d1", "<task-notification><task-id>x</task-id></task-notification>"),
		claudeAssistant("n2", "n1", "m4", "end_turn", textBlock("notification-answer")),
		claudeDone("n3", "n2"),
		// An abandoned branch: the person rewound and edited this prompt.
		claudeUser("x1", "n3", "abandoned request"),
		claudeAssistant("x2", "x1", "m5", "end_turn", textBlock("abandoned-answer")),
		claudeDone("x3", "x2"),
		// Turn 2 replaces it and spans a compaction boundary.
		claudeUser("u2", "n3", "second request"),
		claudeAssistant("b1", "u2", "m6", "tool_use", toolUse("t3")),
		claudeResult("b2", "b1", "b1", "t3", "pre-compaction-result"),
		claudeRecord("k1", "", map[string]any{"type": "system", "subtype": "compact_boundary", "logicalParentUuid": "b2"}),
		claudeUser("k2", "k1", "This session is being continued from a previous conversation", "isCompactSummary"),
		claudeAssistant("b3", "k2", "m7", "end_turn", textBlock("second answer")),
		claudeDone("d2", "b3"),
		// An interrupted turn (even if marked done), then an unfinished turn.
		claudeUser("i1", "d2", "interrupted request"),
		claudeUser("i2", "i1", []any{textBlock("[Request interrupted by user]")}),
		claudeDone("i3", "i2"),
		claudeUser("p1", "i3", "pending request"),
		claudeAssistant("p2", "p1", "m8", "end_turn", textBlock("pending-answer")),
	}
}

func TestClaudeTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), claudeSession+".jsonl")
	writeLines(t, path, claudeLines()...)
	tr, err := parse(path, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != claudeSession || tr.CWD != "/work/oz" || len(tr.Turns) != 2 || tr.Turns[0].ID != "u1" || tr.Turns[1].ID != "u2" {
		t.Fatalf("bad transcript: %+v", tr)
	}
	b, _ := json.Marshal(tr.Turns)
	for _, want := range []string{"first-result", "second-result", "first answer", "pre-compaction-result", "second answer"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("lost %s", want)
		}
	}
	for _, bad := range []string{"private-reasoning", "binary-image", "Stop hook", "effort", "notification", "abandoned", "being continued", "interrupted", "pending"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("leaked %s", bad)
		}
	}

	// Appending a completed turn keeps earlier turns and their numbers.
	writeLines(t, path, append(claudeLines(), claudeDone("p3", "p2"))...)
	later, err := parse(path, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if len(later.Turns) != 3 || later.Turns[2].ID != "p1" || !reflect.DeepEqual(later.Turns[:2], tr.Turns) {
		t.Fatalf("append changed earlier turns: %+v", later.Turns)
	}
}

func TestClaudeWithoutCompletionMarkers(t *testing.T) {
	path := filepath.Join(t.TempDir(), claudeSession+".jsonl")
	writeLines(t, path, claudeUser("u1", "", "one"), claudeAssistant("a1", "u1", "m1", "end_turn", textBlock("done")), claudeUser("u2", "a1", "two"))
	if _, err := parse(path, "claude"); err == nil {
		t.Fatal("unrecognized completion format accepted")
	}
}

func TestClaudeDiscoverySkipsSubagents(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "-work-oz")
	writeLines(t, filepath.Join(project, claudeSession+".jsonl"), claudeLines()...)
	writeLines(t, filepath.Join(project, claudeSession, "subagents", "agent-a1.jsonl"),
		claudeUser("s1", "", "delegated task", "isSidechain"), claudeAssistant("s2", "s1", "ms", "end_turn", textBlock("delegated")), claudeDone("s3", "s2"))
	r := Registry{Version: 2, LearningStartAt: "1999-01-01T00:00:00Z"}
	if err := r.Scan([]Source{{Name: "claude-root", Harness: "claude", Root: root}}); err != nil {
		t.Fatal(err)
	}
	if r.Sources[0].Status != "ok" || len(r.Sessions) != 1 || r.Sessions[0].ID != "claude/"+claudeSession || r.Sessions[0].Error != "" || r.Sessions[0].CompletedTurns != 2 {
		t.Fatalf("bad discovery: %+v", r)
	}
	if _, err := parseCitation("trailmix://session/claude/" + claudeSession + "?turns=1-2"); err != nil {
		t.Fatal(err)
	}
}
