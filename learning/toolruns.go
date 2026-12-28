package learning

import (
	"encoding/json"
	"fmt"
	"regexp"
)

// A run is tool activity with no user message and no substantial assistant
// message in between. Longer runs are the agent carrying out a defined task:
// they dominate review input but rarely hold reusable judgment.
const (
	toolRunMaxCalls  = 15
	toolRunBreakText = 400 // Shorter assistant text is progress narration.
)

// Harnesses record the user's answers to these tools as tool results.
var questionTool = regexp.MustCompile(`(?i)question|user_input`)

// omitToolRuns replaces the calls and results of each long run with a marker,
// keeping all conversation. Apply it only to model input: review digests and
// evidence hashes cover the complete parsed turns.
func omitToolRuns(turns []Turn) []Turn {
	out := make([]Turn, len(turns))
	for i, turn := range turns {
		var kept, run []Event
		calls := 0
		flush := func() {
			if calls > toolRunMaxCalls {
				run = withoutTools(run, calls)
			}
			kept = append(kept, run...)
			run, calls = nil, 0
		}
		questions := map[string]bool{}
		for _, e := range turn.Events {
			if isQuestion(e, questions) {
				flush()
				kept = append(kept, e)
				continue
			}
			text, n := splitTools(e)
			if e.Role == "user" || (e.Role == "assistant" && len(eventText(messageBody(text.Content))) > toolRunBreakText) {
				flush()
			}
			run = append(run, e)
			calls += n
		}
		flush()
		turn.Events = kept
		out[i] = turn
	}
	return out
}

func withoutTools(run []Event, calls int) []Event {
	marker, _ := json.Marshal(fmt.Sprintf("[%d tool calls omitted]", calls))
	var kept []Event
	marked := false
	for _, e := range run {
		text, n := splitTools(e)
		conversation := e.Role == "user" || e.Role == "assistant"
		if conversation && (n == 0 || eventText(messageBody(text.Content)) != "") {
			kept = append(kept, text)
		}
		if !marked && (n > 0 || !conversation) {
			kept = append(kept, Event{Role: "tool", Content: marker})
			marked = true
		}
	}
	return kept
}

// splitTools returns the event without its tool calls, and their number. Pi,
// Claude Code, and OpenCode put calls inside assistant messages; Codex and Pi
// user shell commands use separate events.
func splitTools(e Event) (Event, int) {
	switch e.Role {
	case "function_call", "custom_tool_call", "bashExecution":
		return e, 1
	case "assistant":
	default:
		return e, 0
	}
	var blocks, kept []json.RawMessage
	if json.Unmarshal(messageBody(e.Content), &blocks) != nil {
		return e, 0
	}
	for _, b := range blocks {
		var block struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(b, &block)
		if block.Type != "toolCall" && block.Type != "tool_use" {
			kept = append(kept, b)
		}
	}
	calls := len(blocks) - len(kept)
	if calls > 0 {
		e.Content, _ = json.Marshal(kept)
	}
	return e, calls
}

// messageBody unwraps Pi messages, which keep metadata beside their content.
func messageBody(content json.RawMessage) json.RawMessage {
	var message struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(content, &message) == nil && message.Content != nil {
		return message.Content
	}
	return content
}

// isQuestion reports whether an event asks the user a question through a tool
// or holds the answer. It records call IDs to match answers to questions.
func isQuestion(e Event, asked map[string]bool) bool {
	if e.Role == "user" {
		return false
	}
	type tool struct {
		ID        string `json:"id"`
		CallID    string `json:"call_id"`
		ToolUseID string `json:"tool_use_id"`
		Name      string `json:"name"`
		ToolName  string `json:"toolName"`
	}
	var tools []tool
	var single tool
	if json.Unmarshal(e.Content, &single) == nil {
		tools = append(tools, single)
	}
	var blocks []tool
	if json.Unmarshal(messageBody(e.Content), &blocks) == nil {
		tools = append(tools, blocks...)
	}
	found := false
	for _, t := range tools {
		if questionTool.MatchString(t.Name + t.ToolName) {
			asked[t.ID+t.CallID] = true
			found = true
		}
		if id := t.CallID + t.ToolUseID; id != "" && asked[id] {
			found = true
		}
	}
	return found
}
