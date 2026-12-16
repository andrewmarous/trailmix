package learning

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// openCodeDB builds a fixture with the observed OpenCode v2 tables, reduced to
// the columns Trailmix reads.
func openCodeDB(t *testing.T) (string, func(session, id, kind string, data any, parts ...any), func(string, ...any)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, stmt := range []string{
		`PRAGMA journal_mode=WAL`,
		`CREATE TABLE project (id TEXT PRIMARY KEY, worktree TEXT NOT NULL)`,
		`CREATE TABLE session_v2 (id TEXT PRIMARY KEY, project_id TEXT NOT NULL, parent_id TEXT, directory TEXT NOT NULL,
			fork_session_id TEXT, time_created INTEGER NOT NULL DEFAULT 0, revert TEXT)`,
		`CREATE TABLE session_message (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, type TEXT NOT NULL, seq INTEGER NOT NULL, time_created INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL)`,
		`CREATE TABLE session_part (message_id TEXT NOT NULL, session_id TEXT NOT NULL, ordinal INTEGER NOT NULL, type TEXT NOT NULL, data TEXT NOT NULL)`,
		`INSERT INTO project VALUES ('p1', '/work/oz'), ('p2', '/work/tmix')`,
		`INSERT INTO session_v2 (id, project_id, parent_id, directory) VALUES ('ses_a', 'p1', NULL, '/work/oz'), ('ses_b', 'p2', NULL, '/work/tmix'), ('ses_child', 'p1', 'ses_a', '/work/oz')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	seq := map[string]int{}
	add := func(session, id, kind string, data any, parts ...any) {
		t.Helper()
		seq[session]++
		b, _ := json.Marshal(data)
		var created struct{ Time struct{ Created int64 } }
		_ = json.Unmarshal(b, &created)
		if _, err := db.Exec(`INSERT INTO session_message VALUES (?, ?, ?, ?, ?, ?)`, id, session, kind, seq[session], created.Time.Created, string(b)); err != nil {
			t.Fatal(err)
		}
		for i, p := range parts {
			b, _ := json.Marshal(p)
			var kind struct{ Type string }
			_ = json.Unmarshal(b, &kind)
			if _, err := db.Exec(`INSERT INTO session_part VALUES (?, ?, ?, ?, ?)`, id, session, i, kind.Type, string(b)); err != nil {
				t.Fatal(err)
			}
		}
	}
	exec := func(stmt string, args ...any) {
		t.Helper()
		if _, err := db.Exec(stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	return path, add, exec
}

func ocUser(text string) map[string]any { return ocUserAt(text, 1) }
func ocUserAt(text string, ms int64) map[string]any {
	return map[string]any{"text": text, "time": map[string]any{"created": ms}}
}
func ocIdle(outcome string, ms int64) map[string]any {
	return map[string]any{"outcome": outcome, "time": map[string]any{"created": ms}}
}
func ocText(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
func ocTool(id, status string) map[string]any {
	state := map[string]any{"status": status, "input": map[string]any{"command": "ls"}}
	switch status {
	case "completed":
		state["content"] = []any{ocText(id + "-output"), map[string]any{"type": "image", "data": "binary-image"}}
	case "error":
		state["error"] = map[string]any{"type": "tool.execution", "message": id + "-failed"}
	}
	return map[string]any{"type": "tool", "id": id, "name": "shell", "state": state}
}

func TestOpenCodeDiscovery(t *testing.T) {
	path, add, exec := openCodeDB(t)
	// Trailmix's own OpenCode worker sessions are not discovered.
	exec(`INSERT INTO session_v2 (id, project_id, directory) VALUES ('ses_worker', 'p1', '/private/var/folders/x/T/tmix-learning-123')`)
	add("ses_worker", "w1", "user", ocUser("review these turns"))
	add("ses_worker", "w2", "idle", ocIdle("succeeded", 1796250800000))
	// Turn 1: tool calls, private reasoning, and a request sent mid-turn.
	add("ses_a", "m01", "user", ocUser("first request"))
	add("ses_a", "m02", "assistant", map[string]any{},
		map[string]any{"type": "reasoning", "text": "private-reasoning"}, ocTool("t1", "completed"), ocTool("t2", "error"))
	add("ses_a", "m03", "user", ocUser("also check tests"))
	add("ses_a", "m04", "assistant", map[string]any{}, ocText("first answer"))
	add("ses_a", "m05", "idle", ocIdle("succeeded", 1796250892303))
	// A subagent result arriving after idle starts no turn.
	add("ses_a", "m06", "synthetic", map[string]any{"text": "<background-result>subagent-output</background-result>"})
	add("ses_a", "m07", "assistant", map[string]any{}, ocText("synthetic-answer"))
	add("ses_a", "m08", "idle", ocIdle("succeeded", 1796250900000))
	// Failed and interrupted turns are excluded.
	add("ses_a", "m09", "user", ocUser("failed request"))
	add("ses_a", "m10", "idle", ocIdle("failed", 1796250910000))
	add("ses_a", "m11", "system", map[string]any{"text": "Today's date"})
	add("ses_a", "m12", "user", ocUser("interrupted request"))
	add("ses_a", "m13", "assistant", map[string]any{}, ocTool("t3", "running"))
	add("ses_a", "m14", "idle", ocIdle("interrupted", 1796250920000))
	add("ses_a", "m15", "user", ocUser("second request"))
	add("ses_a", "m16", "assistant", map[string]any{}, ocText("second answer"))
	add("ses_a", "m17", "idle", ocIdle("succeeded", 1796250930000))
	// Still running.
	add("ses_a", "m18", "user", ocUser("pending request"))
	add("ses_a", "m19", "assistant", map[string]any{}, ocText("pending-answer"))
	add("ses_b", "b1", "user", ocUser("other project"))
	add("ses_b", "b2", "idle", ocIdle("succeeded", 1796250940000))
	// Child sessions are prompted by an agent.
	add("ses_child", "c1", "user", ocUser("delegated task"))
	add("ses_child", "c2", "idle", ocIdle("succeeded", 1796250950000))

	r := Registry{Version: 2, LearningStartAt: "1999-01-01T00:00:00Z"}
	if err := r.Scan([]Source{{Name: "opencode-db", Harness: "opencode", Root: path}}); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, s := range r.Sessions {
		if s.Error != "" || s.Path != path {
			t.Fatalf("bad session: %+v", s)
		}
		got[s.ID] = s.CompletedTurns
	}
	if r.Sources[0].Status != "ok" || !reflect.DeepEqual(got, map[string]int{"opencode/ses_a": 2, "opencode/ses_b": 1}) {
		t.Fatalf("bad discovery: %+v", r)
	}
	tr, err := loadSession(r.Sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	if tr.CWD != "/work/oz" || tr.Turns[0].ID != "m01" || tr.Turns[1].ID != "m15" || tr.Turns[0].CompletedAt != "2026-12-02T22:34:52.303Z" {
		t.Fatalf("bad transcript: %+v", tr)
	}
	b, _ := json.Marshal(tr.Turns)
	for _, want := range []string{"first request", "also check tests", "t1-output", "t2-failed", "first answer", "second answer"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("lost %s", want)
		}
	}
	for _, bad := range []string{"private-reasoning", "binary-image", "subagent-output", "synthetic-answer", "failed request", "interrupted", "Today's date", "pending", "delegated"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("leaked %s", bad)
		}
	}
	if _, err := parseCitation("trailmix://session/opencode/ses_a?turns=1-2"); err != nil {
		t.Fatal(err)
	}

	// Completing the pending turn keeps earlier turns and their numbers.
	add("ses_a", "m20", "idle", ocIdle("succeeded", 1796250960000))
	later, err := loadSession(r.Sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(later.Turns) != 3 || later.Turns[2].ID != "m18" || !reflect.DeepEqual(later.Turns[:2], tr.Turns) {
		t.Fatalf("completion changed earlier turns: %+v", later.Turns)
	}
}

func TestOpenCodeUnsupportedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE session (id TEXT)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	r := Registry{Version: 2, LearningStartAt: "1999-01-01T00:00:00Z"}
	if err := r.Scan([]Source{{Name: "opencode-db", Harness: "opencode", Root: path}}); err != nil {
		t.Fatal(err)
	}
	if r.Sources[0].Status != "partial" || len(r.Sessions) != 0 || !strings.Contains(fmt.Sprint(r.Sources[0].Errors), "unsupported OpenCode database") {
		t.Fatalf("schema mismatch not reported: %+v", r.Sources[0])
	}
}

// Observed in OpenCode 2.4.3: a fork copies the parent's messages with their
// original times; staging a revert sets session_v2.revert and keeps the rows.
func TestOpenCodeForkAndRevert(t *testing.T) {
	path, add, exec := openCodeDB(t)
	exec(`INSERT INTO session_v2 (id, project_id, directory, fork_session_id, time_created) VALUES ('ses_fork', 'p1', '/work/oz', 'ses_a', 300)`)
	for _, session := range []string{"ses_a", "ses_fork"} {
		suffix := ""
		if session == "ses_fork" {
			suffix = "_copy"
		}
		add(session, "u1"+suffix, "user", ocUserAt("one", 100))
		add(session, "i1"+suffix, "idle", ocIdle("succeeded", 110))
		add(session, "u2"+suffix, "user", ocUserAt("two", 200))
		add(session, "i2"+suffix, "idle", ocIdle("succeeded", 210))
	}
	add("ses_fork", "notice", "synthetic", map[string]any{"text": "<fork-notice>", "time": map[string]any{"created": 301}})
	add("ses_fork", "f1", "user", ocUserAt("fork three", 302))
	add("ses_fork", "fi1", "idle", ocIdle("succeeded", 310))

	r := Registry{Version: 2, LearningStartAt: "1969-01-01T00:00:00Z"}
	sources := []Source{{Name: "opencode-db", Harness: "opencode", Root: path}}
	turns := func() map[string][]string {
		t.Helper()
		if err := r.Scan(sources); err != nil {
			t.Fatal(err)
		}
		got := map[string][]string{}
		for _, s := range r.Sessions {
			tr, err := loadSession(s)
			if err != nil {
				t.Fatal(err)
			}
			got[s.ID] = []string{}
			for _, turn := range tr.Turns {
				got[s.ID] = append(got[s.ID], turn.ID)
			}
		}
		return got
	}
	want := map[string][]string{"opencode/ses_a": {"u1", "u2"}, "opencode/ses_b": {}, "opencode/ses_fork": {"f1"}}
	if got := turns(); !reflect.DeepEqual(got, want) {
		t.Fatalf("fork duplicated parent turns: %v", got)
	}

	// Staged revert to turn 2: undone turns leave the transcript.
	exec(`UPDATE session_v2 SET revert = '{"messageID":"u2","files":[]}' WHERE id = 'ses_a'`)
	want["opencode/ses_a"] = []string{"u1"}
	if got := turns(); !reflect.DeepEqual(got, want) {
		t.Fatalf("staged revert kept undone turns: %v", got)
	}
	// Clearing the revert restores them.
	exec(`UPDATE session_v2 SET revert = NULL WHERE id = 'ses_a'`)
	want["opencode/ses_a"] = []string{"u1", "u2"}
	if got := turns(); !reflect.DeepEqual(got, want) {
		t.Fatalf("cleared revert lost turns: %v", got)
	}
}
