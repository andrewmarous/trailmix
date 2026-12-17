package learning

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

// readOpenCode reads top-level sessions from an OpenCode SQLite store inside
// one read transaction. An empty id reads every session. Only the fields used
// for evidence are queried; reasoning parts and attachments are never read.
func readOpenCode(path, id string) ([]transcript, error) {
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "query_only(1)")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Child sessions are subagent work prompted by an agent, not a person.
	// Trailmix's own OpenCode worker runs in tmix-* temporary directories.
	rows, err := tx.QueryContext(ctx, `SELECT s.id, s.directory, s.fork_session_id IS NOT NULL, s.time_created,
		json_extract(s.revert, '$.messageID') FROM session_v2 s
		JOIN project p ON p.id = s.project_id
		WHERE s.parent_id IS NULL AND (? = '' OR s.id = ?)
		AND s.directory NOT LIKE '%/tmix-learning-%' AND s.directory NOT LIKE '%/tmix-consolidation-%'
		ORDER BY s.id`, id, id)
	if err != nil {
		return nil, fmt.Errorf("unsupported OpenCode database: %w", err)
	}
	var ts []transcript
	var hs []openCodeHistory
	for rows.Next() {
		var t transcript
		var h openCodeHistory
		var fork bool
		var created int64
		if err = rows.Scan(&t.ID, &t.CWD, &fork, &created, &h.revert); err != nil {
			rows.Close()
			return nil, err
		}
		if fork {
			h.after = created
		}
		ts = append(ts, t)
		hs = append(hs, h)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if id != "" && len(ts) == 0 {
		return nil, fmt.Errorf("OpenCode session %s not found", id)
	}
	for i := range ts {
		if ts[i].Turns, err = openCodeTurns(ctx, tx, ts[i].ID, hs[i]); err != nil {
			return nil, fmt.Errorf("OpenCode session %s: %w", ts[i].ID, err)
		}
	}
	return ts, nil
}

// openCodeHistory limits a session to its own, current messages. A fork
// copies its parent's messages with their original times, so a fork keeps only
// messages created after the fork. A staged revert (undo) hides messages from
// the revert point until the user clears it; a later prompt deletes them.
type openCodeHistory struct {
	after  int64
	revert sql.NullString
}

type openCodeTool struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Status  string          `json:"status"`
	Input   json.RawMessage `json:"input"`
	Content json.RawMessage `json:"content"`
	Error   json.RawMessage `json:"error"`
}

// openCodeTurns groups messages from a person's request to the next idle
// record. Only idle outcome "succeeded" completes a turn; failed, interrupted,
// and still-running turns are excluded. Requests sent while a turn runs join
// that turn. Synthetic input (for example subagent results) starts no turn.
func openCodeTurns(ctx context.Context, tx *sql.Tx, session string, h openCodeHistory) ([]Turn, error) {
	end := int64(1<<63 - 1)
	if h.revert.Valid {
		if err := tx.QueryRowContext(ctx, `SELECT seq FROM session_message WHERE session_id = ? AND id = ?`,
			session, h.revert.String).Scan(&end); err != nil {
			return nil, fmt.Errorf("revert point %s: %w", h.revert.String, err)
		}
	}
	parts := map[string][]Event{}
	rows, err := tx.QueryContext(ctx, `SELECT message_id, type,
		json_extract(data, '$.text'), json_object(
			'id', json_extract(data, '$.id'), 'name', json_extract(data, '$.name'),
			'status', json_extract(data, '$.state.status'), 'input', json_extract(data, '$.state.input'),
			'content', json_extract(data, '$.state.content'), 'error', json_extract(data, '$.state.error'))
		FROM session_part WHERE session_id = ? AND type IN ('text', 'tool') ORDER BY message_id, ordinal`, session)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var message, kind string
		var text sql.NullString
		var raw []byte
		if err = rows.Scan(&message, &kind, &text, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		if kind == "text" {
			if text.String != "" {
				b, _ := json.Marshal([]map[string]string{{"type": "text", "text": text.String}})
				parts[message] = append(parts[message], Event{Role: "assistant", Content: b})
			}
			continue
		}
		var tool openCodeTool
		if err = json.Unmarshal(raw, &tool); err != nil {
			rows.Close()
			return nil, err
		}
		call, _ := json.Marshal([]map[string]any{{"type": "tool_use", "id": tool.ID, "name": tool.Name, "input": tool.Input}})
		parts[message] = append(parts[message], Event{Role: "assistant", Content: call})
		if tool.Status == "completed" || tool.Status == "error" {
			result, _ := json.Marshal([]map[string]any{{"type": "tool_result", "tool_use_id": tool.ID,
				"is_error": tool.Status == "error", "content": openCodeResult(tool)}})
			parts[message] = append(parts[message], Event{Role: "tool_result", Content: result})
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}

	rows, err = tx.QueryContext(ctx, `SELECT id, type, json_extract(data, '$.text'),
		json_extract(data, '$.outcome'), json_extract(data, '$.time.created')
		FROM session_message WHERE session_id = ? AND time_created >= ? AND seq < ? ORDER BY seq`, session, h.after, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	turns := []Turn{}
	var current *Turn
	for rows.Next() {
		var id, kind string
		var text, outcome sql.NullString
		var created sql.NullInt64
		if err = rows.Scan(&id, &kind, &text, &outcome, &created); err != nil {
			return nil, err
		}
		switch kind {
		case "user":
			content, _ := json.Marshal(text.String)
			if current == nil {
				current = &Turn{ID: id}
			}
			current.Events = append(current.Events, Event{Role: "user", Content: content})
		case "assistant":
			if current != nil {
				current.Events = append(current.Events, parts[id]...)
			}
		case "idle":
			if current != nil && outcome.String == "succeeded" {
				if !created.Valid {
					return nil, fmt.Errorf("idle record %s has no time", id)
				}
				current.CompletedAt = time.UnixMilli(created.Int64).UTC().Format(time.RFC3339Nano)
				turns = append(turns, *current)
			}
			current = nil
		}
	}
	return turns, rows.Err()
}

// openCodeResult keeps text output and the error message, not attachments.
func openCodeResult(tool openCodeTool) any {
	if tool.Status == "error" {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(tool.Error, &e)
		return e.Message
	}
	var blocks []map[string]json.RawMessage
	_ = json.Unmarshal(tool.Content, &blocks)
	kept := []map[string]json.RawMessage{}
	for _, b := range blocks {
		if string(b["type"]) == `"text"` {
			kept = append(kept, map[string]json.RawMessage{"type": b["type"], "text": b["text"]})
		}
	}
	return kept
}
