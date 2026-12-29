package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/retrieval"
	"github.com/andrewmarous/trailmix/vault"
	"github.com/gofrs/flock"
)

func workerFixture(t *testing.T, harness, policy string) (config.Config, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	c := config.Defaults(home)
	c.Vault.Path = filepath.Join(home, "vault")
	c.Learning.Harness = harness
	c.Learning.Publication = policy
	c.Learning.MaxTurns = 1
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Init(); err != nil {
		t.Fatal(err)
	}
	if err := v.Write("navigation/index.md", []byte("# Memory map\n\nUse search to find relevant notes.\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(navigationStatePath(c), navigationState{Vault: c.Vault.Path, Pending: []string{}, Version: navigationVersion}); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(home, "source")
	timedPi(t, filepath.Join(source, "pi.jsonl"), "p", "2000-01-01T00:00:00Z")
	c.Learning.Sources = config.Sources{Pi: source}
	store := Store{Dir: c.Learning.StateDir}
	if _, err := store.Initialize(); err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(func(r *Registry) error {
		r.Sources = []Source{{Harness: "pi", Root: source}}
		return r.SetStartAt("1999-01-01T00:00:00Z")
	}); err != nil {
		t.Fatal(err)
	}
	resultFile := filepath.Join(home, "response.json")
	c.Learning.Executable = filepath.Join(home, harness)
	script := `#!/bin/sh
if [ "$1" = "--help" ] || [ "$2" = "--help" ]; then
 echo '--print --no-tools --no-session --no-extensions --no-context-files --no-mcp --no-skills --no-prompt-templates --no-themes --no-approve --ephemeral --output-schema --output-last-message --sandbox --skip-git-repo-check --disable --safe-mode --restricted --no-session-persistence --strict-mcp-config --disable-slash-commands --tools --permission-mode --permission-prompts --output-format --json-schema --system-prompt --standalone --agent --format --title --model'
 exit 0
fi
if [ "$1" = "session" ]; then printf '%s\n' "$3" >> '` + filepath.Join(home, "deleted") + `'; exit 0; fi
env | grep '^OPENCODE_' > '` + filepath.Join(home, "env") + `'
printf '%s\n' "$@" > '` + filepath.Join(home, "args") + `'
output=''
claude=''
opencode=''
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--output-last-message" ]; then shift; output="$1"; fi
 if [ "$1" = "--json-schema" ]; then claude=1; fi
 if [ "$1" = "--standalone" ]; then opencode=1; fi
 shift
done
emit() {
 if [ -n "$output" ]; then cp "$1" "$output"
 elif [ -n "$opencode" ]; then printf '{"type":"step_start","sessionID":"ses_worker"}\n{"type":"text","sessionID":"ses_worker","part":{"text":"%s"}}\n' "$(sed 's/\\/\\\\/g; s/"/\\"/g' "$1")"
 elif [ -n "$claude" ]; then printf '{"type":"system","subtype":"init"}\n{"type":"result","subtype":"success","is_error":false,"structured_output":%s}\n' "$(cat "$1")"
 else cat "$1"; fi
}
cat > '` + filepath.Join(home, "request.json") + `'
if grep -q '"task":"consolidation"' '` + filepath.Join(home, "request.json") + `'; then
 if [ -n "$TMIX_CONSOLIDATION_GUARD_STATUS" ]; then printf ready > "$TMIX_CONSOLIDATION_GUARD_STATUS"; fi
 cp '` + filepath.Join(home, "request.json") + `' '` + filepath.Join(home, "consolidation-input.json") + `'
 result='` + filepath.Join(home, "consolidation-response.json") + `'
 if [ ! -f "$result" ]; then
  completed=$(grep -o '"[^"]*\.md":"[a-f0-9]*"' '` + filepath.Join(home, "request.json") + `' | cut -d: -f1 | paste -sd, -)
  printf '{"summary":"No consolidation needed.","changes":[],"completed":[%s]}' "$completed" > '` + filepath.Join(home, "consolidation-default.json") + `'
  result='` + filepath.Join(home, "consolidation-default.json") + `'
 fi
 emit "$result"
 exit 0
fi
cp '` + filepath.Join(home, "request.json") + `' '` + filepath.Join(home, "input.json") + `'
result='` + resultFile + `'
if grep -q '"task":"navigation"' '` + filepath.Join(home, "input.json") + `'; then
 result='` + filepath.Join(home, "navigation-response.json") + `'
 if [ ! -f "$result" ]; then
  printf '%s' '{"summary":"Navigation already describes the available topics.","changes":[]}' > "$result"
 fi
fi
emit "$result"
`
	if err := os.WriteFile(c.Learning.Executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	setResponse(t, resultFile, Result{Summary: "No reusable lesson.", Changes: []Change{}})
	return c, resultFile
}
func setResponse(t *testing.T, path string, result Result) {
	t.Helper()
	b, _ := json.Marshal(result)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}
func assertReviewed(t *testing.T, c config.Config, count int) {
	t.Helper()
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error {
		if r.Sessions[0].ReviewedTurns != count {
			t.Fatalf("wrong progress: %+v", r.Sessions[0])
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func lessonResult() Result {
	return Result{Summary: "Verified retry procedure.", Changes: []Change{{Path: "procedures/retry.md", Content: "# Retry transient failures\n\nRetry only verified transient failures.\n\n[Evidence](trailmix://session/pi/p?turns=1)\n", Evidence: []Evidence{{SessionID: "pi/p", Turn: 1}}}}}
}
func TestWorkerDrainsAllSessionsInBatches(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "second.jsonl"), "second", "2000-01-03T00:00:00Z")
	s, err := RunOnce(context.Background(), c)
	if err != nil || s.Status != "completed" {
		t.Fatalf("%+v %v", s, err)
	}
	if s.SessionsTargeted != 2 || s.SessionsCompleted != 2 || s.TurnsTargeted != 3 || s.TurnsCompleted != 3 || s.BatchesCompleted != 3 || s.TurnsRemaining != 0 {
		t.Fatalf("wrong invocation report: %+v", s)
	}
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error {
		if len(r.Sessions) != 2 || r.Sessions[0].ReviewedTurns != 2 || r.Sessions[1].ReviewedTurns != 1 {
			t.Fatalf("did not drain all sessions: %+v", r.Sessions)
		}
		if len(r.Runs) != 3 {
			t.Fatalf("expected three bounded batches, got %+v", r.Runs)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAdaptersAndBoundedWorker(t *testing.T) {
	for _, h := range []string{"pi", "codex", "claude", "opencode"} {
		t.Run(h, func(t *testing.T) {
			c, _ := workerFixture(t, h, "automatic")
			if err := Doctor(context.Background(), c); err != nil {
				t.Fatal(err)
			}
			timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
			s, err := RunOnce(context.Background(), c)
			if err != nil || s.Status != "completed" {
				t.Fatalf("%+v %v", s, err)
			}
			assertReviewed(t, c, 2)
			s, err = RunOnce(context.Background(), c)
			if err != nil || s.Status != "no_work" {
				t.Fatalf("%+v %v", s, err)
			}
			args, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "args"))
			if h == "pi" && !strings.Contains(string(args), "--no-tools") {
				t.Fatal("Pi tools enabled")
			}
			if h == "codex" && (!strings.Contains(string(args), "read-only") || strings.Contains(string(args), "dangerously")) {
				t.Fatal("unsafe Codex arguments")
			}
			for _, want := range []string{"--safe-mode\n", "--restricted\n", "--no-session-persistence\n", "--strict-mcp-config\n", "--tools\n\n", "dontAsk\n"} {
				if h == "claude" && !strings.Contains(string(args), want) {
					t.Fatalf("unsafe Claude Code arguments, missing %q: %s", want, args)
				}
			}
			if h == "opencode" {
				env, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "env"))
				deleted, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "deleted"))
				for _, want := range []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_CLAUDE_CODE=1", "OPENCODE_CONFIG_DIR=", `"permission":{"*":"deny"}`} {
					if !strings.Contains(string(env), want) {
						t.Fatalf("OpenCode worker not isolated, missing %q: %s", want, env)
					}
				}
				if !strings.Contains(string(args), "--standalone\n") || !strings.HasPrefix(string(deleted), "ses_worker\n") {
					t.Fatalf("OpenCode args %s, deleted sessions %q", args, deleted)
				}
			}
		})
	}
}
func TestProposalApprovalAndAutomaticPublishing(t *testing.T) {
	for _, policy := range []string{"automatic", "proposals"} {
		t.Run(policy, func(t *testing.T) {
			c, response := workerFixture(t, "pi", policy)
			setResponse(t, response, lessonResult())
			s, err := RunOnce(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			if policy == "proposals" {
				if s.Status != "awaiting_approval" {
					t.Fatal(s)
				}
				assertReviewed(t, c, 0)
				if err = os.Remove(c.Learning.Executable); err != nil {
					t.Fatal(err)
				}
				again, err := RunOnce(context.Background(), c)
				if err != nil || again.RunID != s.RunID || again.Status != "awaiting_approval" {
					t.Fatalf("proposal was rerun: %+v %v", again, err)
				}
				if err = ApplyProposal(c, s.RunID); err != nil {
					t.Fatal(err)
				}
			} else if s.Status != "completed" {
				t.Fatal(s)
			}
			assertReviewed(t, c, 1)
			v, _ := vault.Open(c.Vault.Path)
			if _, err = v.Read("procedures/retry"); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestRecoversDurablePartiallyPublishedResult(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	var runID string
	var packets []Packet
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error {
		run, err := r.Begin("pi/p")
		if err != nil {
			return err
		}
		run.WorkerVault = c.Vault.Path
		runID = run.ID
		packets, err = r.Read(runID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result := lessonResult()
	result.Changes[0].Content += "\n[[procedures/backoff]]\n"
	result.Changes = append(result.Changes, Change{Path: "procedures/backoff.md", Content: "# Backoff\n\nWait between retries.\n\n[Evidence](trailmix://session/pi/p?turns=1)\n", Evidence: []Evidence{{SessionID: "pi/p", Turn: 1}}})
	proposal, err := makeProposal(c, runID, result, packets, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if err = writeJSON(proposalPath(c.Learning.StateDir, runID), proposal); err != nil {
		t.Fatal(err)
	}
	v, _ := vault.Open(c.Vault.Path)
	if err = v.Write(result.Changes[0].Path, []byte(result.Changes[0].Content), false); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(c.Learning.Executable)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(c.Learning.Executable); err != nil {
		t.Fatal(err)
	}
	status, err := RunOnce(context.Background(), c)
	// Lesson recovery needs no model, but subsequent navigation upkeep does.
	if err == nil || !strings.Contains(status.NavigationError, "navigation review") || status.RunID != runID || status.TurnsCompleted != 1 {
		t.Fatalf("failed recovery: %+v %v", status, err)
	}
	assertReviewed(t, c, 1)
	if err = os.WriteFile(c.Learning.Executable, script, 0700); err != nil {
		t.Fatal(err)
	}
	status, err = RunOnce(context.Background(), c)
	if err != nil || status.Status != "no_work" {
		t.Fatalf("%+v %v", status, err)
	}
	if _, err = v.Navigate("procedures/retry"); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidResultsNeverAdvanceAndRetry(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	if err := os.WriteFile(response, []byte("not JSON"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunOnce(context.Background(), c); err == nil {
		t.Fatal("exit zero accepted without a result")
	}
	assertReviewed(t, c, 0)
	setResponse(t, response, Result{Summary: "No useful lesson.", Changes: []Change{}})
	retryNow(t, c.Learning.StateDir)
	if _, err := RunOnce(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	assertReviewed(t, c, 1)
}
func TestPublicationRejectsConcurrentEditAndBadLinks(t *testing.T) {
	c, response := workerFixture(t, "pi", "proposals")
	setResponse(t, response, lessonResult())
	s, err := RunOnce(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err = AddGuidance(c.Vault.Path, "procedures/retry", "# A concurrent edit\n", false); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.RunID); err == nil {
		t.Fatal("overwrote concurrent edit")
	}
	assertReviewed(t, c, 0)
	// Reconcile the conflict and ensure broken links also prevent advancement.
	if err = os.Remove(filepath.Join(c.Vault.Path, "procedures/retry.md")); err != nil {
		t.Fatal(err)
	}
	p, err := loadProposal(c.Learning.StateDir, s.RunID)
	if err != nil {
		t.Fatal(err)
	}
	p.Result.Changes[0].Content += "\n[[missing/target]]\n"
	if err = writeJSON(proposalPath(c.Learning.StateDir, s.RunID), p); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.RunID); err == nil {
		t.Fatal("published broken links")
	}
	assertReviewed(t, c, 0)
}
func TestWorkerLockAndEvidenceValidation(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	lock := flock.New(filepath.Join(c.Learning.StateDir, "worker.lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	s, err := RunOnce(context.Background(), c)
	if err != nil || s.Status != "busy" {
		t.Fatalf("%+v %v", s, err)
	}
	_ = lock.Unlock()
	result := lessonResult()
	result.Changes[0].Evidence[0].Turn = 2
	setResponse(t, response, result)
	if _, err = RunOnce(context.Background(), c); err == nil {
		t.Fatal("accepted evidence outside bounded snapshot")
	}
	assertReviewed(t, c, 0)
}
func TestPublicationPreservesAttachmentLinks(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	if err := os.WriteFile(filepath.Join(c.Vault.Path, "evidence.pdf"), []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	result := lessonResult()
	result.Changes[0].Content += "\n[[evidence.pdf]]\n"
	setResponse(t, response, result)
	if _, err := RunOnce(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	assertReviewed(t, c, 1)
}

func TestWorkerUsesConfigInsteadOfRememberedSources(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	c.Learning.Sources = config.Sources{}
	s, err := RunOnce(context.Background(), c)
	if err != nil || s.Status != "no_work" {
		t.Fatalf("disabled sources still produced work: %+v %v", s, err)
	}
	c.Learning.Sources.Pi = filepath.Join(filepath.Dir(c.Vault.Path), "source")
	s, err = RunOnce(context.Background(), c)
	if err != nil || s.Status != "completed" {
		t.Fatalf("configured source was not reviewed: %+v %v", s, err)
	}
	assertReviewed(t, c, 1)
}

func TestAdapterTimeout(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	c.Learning.Timeout = "1s"
	if err := os.WriteFile(c.Learning.Executable, []byte("#!/bin/sh\nsleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := RunOnce(context.Background(), c); err == nil {
		t.Fatal("worker did not time out")
	}
	assertReviewed(t, c, 0)
}

func TestWorkerRefreshesSearchIndexAfterPublication(t *testing.T) {
	c, resultFile := workerFixture(t, "pi", "automatic")
	c.Retrieval.StateDir = filepath.Join(t.TempDir(), "retrieval")
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("procedures/retry.md", []byte("# Retry\n\nAlways retry immediately.\n"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := retrieval.IndexConfigured(context.Background(), v, c.Retrieval); err != nil {
		t.Fatal(err)
	}
	setResponse(t, resultFile, lessonResult())
	s, err := RunOnce(context.Background(), c)
	if err != nil || s.Status != "completed" || s.IndexError != "" {
		t.Fatalf("%+v %v", s, err)
	}
	database, _ := retrieval.DatabasePath(v, c.Retrieval.StateDir)
	report, err := retrieval.Search(context.Background(), v, retrieval.SearchOptions{Database: database, Mode: "text", Query: "retry", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Warnings) != 0 || len(report.Results) != 1 || report.Results[0].Path != "procedures/retry.md" || !strings.Contains(report.Results[0].Snippet, "verified transient") {
		t.Fatalf("index is stale after learning: %+v", report)
	}
}

func TestWorkerReportsIndexFailureAfterLearning(t *testing.T) {
	c, resultFile := workerFixture(t, "pi", "automatic")
	c.Retrieval.StateDir = filepath.Join(t.TempDir(), "retrieval")
	c.Retrieval.Mode = "hybrid"
	setResponse(t, resultFile, lessonResult())
	s, err := RunOnce(context.Background(), c)
	if err == nil || s.IndexError == "" || s.TurnsCompleted != 1 || !strings.Contains(err.Error(), "run tmix index") {
		t.Fatalf("%+v %v", s, err)
	}
	if LoadFailureStatus(c.Learning.StateDir).IndexError == "" {
		t.Fatal("index failure was not retained")
	}
}

func TestClaudeCodeResults(t *testing.T) {
	c, _ := workerFixture(t, "claude", "automatic")
	dir := filepath.Dir(c.Learning.Executable)
	ok := `{"type":"result","subtype":"success","is_error":false,"structured_output":{"summary":"Nothing.","changes":[]}}`
	for name, tc := range map[string]struct {
		stdout, readDir string
		wantErr         string
	}{
		"success":       {stdout: ok},
		"consolidation": {stdout: ok, readDir: dir},
		"error result":  {stdout: `{"type":"result","subtype":"error_during_execution","is_error":true}`, wantErr: "error_during_execution"},
		"no output":     {stdout: `{"type":"result","subtype":"success","is_error":false}`, wantErr: "invalid harness result"},
		"no result":     {stdout: `{"type":"system"}`, wantErr: "did not produce"},
		"budget":        {stdout: strings.Repeat(`{"type":"assistant"}`+"\n", 49) + ok, wantErr: "budget"},
	} {
		t.Run(name, func(t *testing.T) {
			script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + filepath.Join(dir, "args") + "'\ncat >/dev/null\ncat <<'EOF'\n" + tc.stdout + "\nEOF\n"
			if err := os.WriteFile(c.Learning.Executable, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			r, err := invokeReviewIn(context.Background(), c, []byte(`{}`), "instructions", resultSchema, tc.readDir)
			if tc.wantErr == "" && (err != nil || r.Summary != "Nothing.") {
				t.Fatalf("%+v %v", r, err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("want %q, got %v", tc.wantErr, err)
			}
			args, _ := os.ReadFile(filepath.Join(dir, "args"))
			if tc.readDir != "" && !strings.Contains(string(args), "--tools\nRead,Grep,Glob\n") {
				t.Fatalf("consolidation tools: %s", args)
			}
		})
	}
}

func TestOpenCodeResults(t *testing.T) {
	c, _ := workerFixture(t, "opencode", "automatic")
	dir := filepath.Dir(c.Learning.Executable)
	text := func(s string) string {
		b, _ := json.Marshal(map[string]any{"type": "text", "sessionID": "ses_w", "part": map[string]string{"text": s}})
		return string(b)
	}
	ok := text(`{"summary":"Nothing.","changes":[]}`)
	for name, tc := range map[string]struct {
		stdout, readDir string
		exit            int
		wantErr         string
	}{
		"success":       {stdout: text("thinking out loud") + "\n" + ok},
		"consolidation": {stdout: ok, readDir: t.TempDir()},
		"error event":   {stdout: `{"type":"error","sessionID":"ses_w","error":{"type":"provider.no-route"}}`, exit: 1, wantErr: "provider.no-route"},
		"no text":       {stdout: `{"type":"step_start","sessionID":"ses_w"}`, wantErr: "invalid harness result"},
		"budget":        {stdout: strings.Repeat(`{"type":"step_start","sessionID":"ses_w"}`+"\n", 49) + ok, wantErr: "budget"},
	} {
		t.Run(name, func(t *testing.T) {
			os.Remove(filepath.Join(dir, "deleted"))
			script := "#!/bin/sh\nif [ \"$1\" = session ]; then echo \"$3\" >> '" + filepath.Join(dir, "deleted") + "'; exit 0; fi\n" +
				"env | grep '^OPENCODE_CONFIG_CONTENT' > '" + filepath.Join(dir, "env") + "'\ncat >/dev/null\ncat <<'EOF'\n" + tc.stdout + "\nEOF\nexit " + fmt.Sprint(tc.exit) + "\n"
			if err := os.WriteFile(c.Learning.Executable, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			r, err := invokeReviewIn(context.Background(), c, []byte(`{}`), "instructions", resultSchema, tc.readDir)
			if tc.wantErr == "" && (err != nil || r.Summary != "Nothing.") {
				t.Fatalf("%+v %v", r, err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("want %q, got %v", tc.wantErr, err)
			}
			// The worker session is deleted on success and failure.
			if deleted, _ := os.ReadFile(filepath.Join(dir, "deleted")); string(deleted) != "ses_w\n" {
				t.Fatalf("worker session not deleted: %q", deleted)
			}
			env, _ := os.ReadFile(filepath.Join(dir, "env"))
			if tc.readDir != "" && !strings.Contains(string(env), `"external_directory":"deny"`) {
				t.Fatalf("consolidation permissions: %s", env)
			}
		})
	}

	// A symlink in the consolidation bundle is refused before OpenCode starts.
	bundle := t.TempDir()
	if err := os.Symlink("/etc/hosts", filepath.Join(bundle, "link.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := invokeReviewIn(context.Background(), c, []byte(`{}`), "instructions", resultSchema, bundle); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlinked bundle accepted: %v", err)
	}
}
