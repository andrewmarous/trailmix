package learning

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// openCodeArgs runs a private server (--standalone) so the environment from
// openCodeEnv applies; the shared background service would ignore it.
var openCodeArgs = []string{"run", "--standalone", "--agent", "trailmix", "--format", "json", "--title", "trailmix learning"}

// openCodeEnv isolates a worker invocation. An empty config directory drops
// user plugins, MCP servers, agents, and global instructions; project config
// and Claude Code files are disabled. The inline agent denies every tool, or
// allows only read/grep/glob inside the working directory for consolidation.
// Credentials stay in the user's OpenCode database so token refreshes persist.
func openCodeEnv(configDir, instructions string, consolidation bool) []string {
	permission := map[string]string{"*": "deny"}
	if consolidation {
		permission = map[string]string{"*": "deny", "read": "allow", "grep": "allow", "glob": "allow", "external_directory": "deny"}
	}
	content, _ := json.Marshal(map[string]any{"agent": map[string]any{"trailmix": map[string]any{
		"mode": "primary", "prompt": instructions, "permission": permission}}})
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "OPENCODE_CONFIG") && !strings.HasPrefix(kv, "OPENCODE_CLI_CONFIG") {
			env = append(env, kv)
		}
	}
	return append(env, "OPENCODE_CONFIG_DIR="+configDir, "OPENCODE_CONFIG_CONTENT="+string(content),
		"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", "OPENCODE_DISABLE_AUTOUPDATE=1")
}

// OpenCode follows symlinks inside the working directory. Trailmix builds the
// bundle from regular files; refuse to start if that ever changes.
func rejectSymlinks(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			err = fmt.Errorf("consolidation bundle contains a symlink: %s", path)
		}
		return err
	})
}

// deleteOpenCodeSession removes the worker's session from the user's database,
// including after failures. Discovery also skips Trailmix worker directories.
func deleteOpenCodeSession(exe string, env []string, dir, session string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "session", "delete", session, "--standalone")
	cmd.Env, cmd.Dir = env, dir
	prepareProcess(cmd)
	_ = cmd.Run()
}

// openCodeStream keeps the session ID, the last text part, and any error from
// `opencode run --format json`, and bounds model steps like Claude Code.
type openCodeStream struct {
	cancel    context.CancelFunc
	pending   []byte
	session   string
	text      []byte
	err       string
	errEvent  string
	steps     int
	exhausted bool
}

func (w *openCodeStream) Write(b []byte) (int, error) {
	w.pending = append(w.pending, b...)
	for {
		i := bytes.IndexByte(w.pending, '\n')
		if i < 0 {
			break
		}
		var event struct {
			Type    string `json:"type"`
			Session string `json:"sessionID"`
			Part    struct {
				Text string `json:"text"`
			} `json:"part"`
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		if json.Unmarshal(w.pending[:i], &event) == nil {
			if w.session == "" {
				w.session = event.Session
			}
			switch event.Type {
			case "step_start":
				w.steps++
			case "text":
				w.text = []byte(event.Part.Text)
			case "error":
				w.err = event.Error.Type
				w.errEvent = string(w.pending[:i])
			}
		}
		w.pending = w.pending[i+1:]
	}
	if w.steps > 48 || len(w.pending) > 1024*1024 || len(w.text) > resultLimit+1 {
		w.exhausted = true
		w.pending = nil
		w.cancel()
	}
	return len(b), nil
}
