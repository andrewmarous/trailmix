package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/vault"
)

func consolidationFixture(t *testing.T, harness, policy string) (config.Config, string) {
	t.Helper()
	c, _ := workerFixture(t, harness, policy)
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error { return r.Scan(ConfiguredSources(c.Learning.Sources)) }); err != nil {
		t.Fatal(err)
	}
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("procedures/retry.md", []byte("# Retry\n\nIncorrect broad rule.\n\nSession `pi/p`, turn 1.\n"), false); err != nil {
		t.Fatal(err)
	}
	return c, filepath.Join(filepath.Dir(c.Learning.Executable), "consolidation-response.json")
}
func correctedConsolidation() Result {
	r := lessonResult()
	r.Summary = "Narrow rule using original evidence."
	r.Completed = []string{"procedures/retry.md"}
	return r
}

func TestConsolidationPublishesAndRefreshesMapsWithoutReviewProgress(t *testing.T) {
	for _, h := range []string{"pi", "codex", "claude"} {
		t.Run(h, func(t *testing.T) {
			c, response := consolidationFixture(t, h, "automatic")
			setResponse(t, response, correctedConsolidation())
			status, err := Consolidate(context.Background(), c, nil)
			if err != nil || status.Status != "completed" || !status.ConsolidationCompleted {
				t.Fatalf("%+v %v", status, err)
			}
			body, err := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
			if err != nil || string(body) != lessonResult().Changes[0].Content {
				t.Fatalf("published %q %v", body, err)
			}
			assertReviewed(t, c, 0)
			s, err := loadConsolidationState(c)
			if err != nil || s.Active != nil || len(s.Pending) != 0 || s.SweepCursor != "procedures/retry.md" {
				t.Fatalf("completion: %+v %v", s, err)
			}
			nav, err := loadNavigationState(c)
			if err != nil || nav.Dirty {
				t.Fatalf("navigation not finished: %+v %v", nav, err)
			}
			p, err := loadProposal(c.Learning.StateDir, status.ConsolidationID)
			if err != nil || !p.Completed {
				t.Fatalf("proposal not durable: %+v %v", p, err)
			}
			if err = ApplyProposal(c, status.ConsolidationID); err != nil {
				t.Fatalf("completion not idempotent: %v", err)
			}
			args, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "args"))
			// The final request is navigation. The consolidation input itself records
			// the explicit selected set and not arbitrary transcripts.
			input, _ := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "consolidation-input.json"))
			if !strings.Contains(string(input), `"selected":{"procedures/retry.md":`) {
				t.Fatalf("wrong selected input: %s; args %s", input, args)
			}
		})
	}
}

func TestPiConsolidationEnablesOnlyReadTools(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	dir := t.TempDir()
	if _, err := invokeReviewIn(context.Background(), c, []byte(`{"task":"consolidation","selected":{"note.md":"abc"}}`), consolidationInstructions, consolidationSchema, dir); err != nil {
		t.Fatal(err)
	}
	args, err := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "args"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "--no-tools") || !strings.Contains(string(args), "--tools\nread,grep,find,ls\n") {
		t.Fatalf("consolidation must expose read-only tools: %s", args)
	}
}

func TestConsolidationRepairsGenerationErrors(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	bad := correctedConsolidation()
	bad.Changes[0].Content = "# Retry\nDropped provenance."
	setResponse(t, response, bad)
	good := response + ".good"
	setResponse(t, good, correctedConsolidation())
	script, err := os.ReadFile(c.Learning.Executable)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(filepath.Dir(response), "attempted")
	old := "result='" + response + "'"
	replacement := old + "\n if [ -f '" + marker + "' ]; then result='" + good + "'; else touch '" + marker + "'; fi"
	if err = os.WriteFile(c.Learning.Executable, []byte(strings.Replace(string(script), old, replacement, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(filepath.Join(filepath.Dir(response), "consolidation-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(input), "drops provenance") || !strings.Contains(string(input), `"previous":`) {
		t.Fatalf("repair lacked actionable context: %s", input)
	}
	p, err := loadProposal(c.Learning.StateDir, status.ConsolidationID)
	if err != nil || p.Result.Summary != "Narrow rule using original evidence." {
		t.Fatalf("wrong repaired output: %+v %v", p, err)
	}
	body, _ := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
	if string(body) != lessonResult().Changes[0].Content {
		t.Fatalf("repair not published: %s", body)
	}
}

func TestConsolidationExhaustionAndDiscardPreservePendingWork(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	bad := correctedConsolidation()
	bad.Completed = []string{"not-selected.md"}
	setResponse(t, response, bad)
	status, err := Consolidate(context.Background(), c, nil)
	if err == nil || !strings.Contains(err.Error(), "exhausted repair attempts") {
		t.Fatalf("%+v %v", status, err)
	}
	s, err := loadConsolidationState(c)
	if err != nil || s.Active.Attempts != 3 || len(s.Pending) != 1 {
		t.Fatalf("lost failed run: %+v %v", s, err)
	}
	body, _ := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
	if !strings.Contains(string(body), "Incorrect broad rule") {
		t.Fatalf("invalid output published: %s", body)
	}
	assertReviewed(t, c, 0)
	setResponse(t, response, correctedConsolidation())
	if _, err = Consolidate(context.Background(), c, nil); err == nil {
		t.Fatal("reset bounded attempts without disposition")
	}
	if err = DiscardConsolidation(c, status.ConsolidationID); err != nil {
		t.Fatal(err)
	}
	if _, err = Consolidate(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}
	body, _ = os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
	if string(body) != lessonResult().Changes[0].Content {
		t.Fatalf("discard lost queued work: %s", body)
	}
}

func TestConsolidationApprovalRevalidatesEvidenceAndRecoversPartialWrites(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "proposals")
	result := correctedConsolidation()
	result.Changes = append(result.Changes, Change{Path: "procedures/details.md", Content: "# Details\n\n[Evidence](trailmix://session/pi/p?turns=1)\n", Evidence: []Evidence{{SessionID: "pi/p", Turn: 1}}})
	setResponse(t, response, result)
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil || status.Status != "awaiting_approval" {
		t.Fatalf("%+v %v", status, err)
	}
	// Simulate the first write succeeding before interruption.
	v, _ := vault.Open(c.Vault.Path)
	if err = v.Write(result.Changes[0].Path, []byte(result.Changes[0].Content), true); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(c.Learning.Executable); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, status.ConsolidationID); err != nil {
		t.Fatal(err)
	}
	b, err := v.Read("procedures/details")
	if err != nil || string(b) != result.Changes[1].Content {
		t.Fatalf("recovery: %s %v", b, err)
	}
	assertReviewed(t, c, 0)
}

func TestConsolidationSourceLossIsNotRepaired(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	setResponse(t, response, correctedConsolidation())
	script, err := os.ReadFile(c.Learning.Executable)
	if err != nil {
		t.Fatal(err)
	}
	marker := "result='" + response + "'"
	replacement := marker + "\n rm '" + filepath.Join(c.Learning.Sources.Pi, "pi.jsonl") + "'"
	if err = os.WriteFile(c.Learning.Executable, []byte(strings.Replace(string(script), marker, replacement, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	status, err := Consolidate(context.Background(), c, nil)
	if err == nil {
		t.Fatal("published after evidence disappeared")
	}
	s, loadErr := loadConsolidationState(c)
	if loadErr != nil || s.Active == nil || s.Active.Attempts != 1 {
		t.Fatalf("external failure retried: %+v %v (%v)", s, loadErr, err)
	}
	if status.ConsolidationCompleted {
		t.Fatal("reported incomplete review as completed")
	}
	body, _ := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
	if !strings.Contains(string(body), "Incorrect broad rule") {
		t.Fatalf("published: %s", body)
	}
}

func TestNavigationCannotRunAheadOfPendingConsolidation(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "proposals")
	setResponse(t, response, correctedConsolidation())
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = BuildNavigation(context.Background(), c); err == nil || !strings.Contains(err.Error(), "finish or discard consolidation") {
		t.Fatalf("navigation bypassed pending run: %v", err)
	}
	resumed, err := Consolidate(context.Background(), c, nil)
	if err != nil || resumed.ConsolidationID != status.ConsolidationID || resumed.Status != "awaiting_approval" {
		t.Fatalf("resume: %+v %v", resumed, err)
	}
}

func TestConsolidationRejectsChangedSourcesBeforeAnyWrite(t *testing.T) {
	for _, source := range []string{"note", "session"} {
		t.Run(source, func(t *testing.T) {
			c, response := consolidationFixture(t, "pi", "proposals")
			setResponse(t, response, correctedConsolidation())
			status, err := Consolidate(context.Background(), c, nil)
			if err != nil {
				t.Fatal(err)
			}
			if source == "note" {
				v, _ := vault.Open(c.Vault.Path)
				err = v.Write("procedures/retry.md", []byte("# Concurrent edit\n"), true)
			} else {
				err = os.Remove(filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"))
			}
			if err != nil {
				t.Fatal(err)
			}
			err = ApplyProposal(c, status.ConsolidationID)
			if err == nil {
				t.Fatal("published stale proposal")
			}
			body, _ := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
			if string(body) == lessonResult().Changes[0].Content {
				t.Fatalf("wrote invalidated proposal: %s", body)
			}
			assertReviewed(t, c, 0)
		})
	}
}

func TestConsolidationQueueBatchesAndDetectsManualChanges(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	v, _ := vault.Open(c.Vault.Path)
	for i := 0; i < 7; i++ {
		if err := v.Write(fmt.Sprintf("topic/%d.md", i), []byte(fmt.Sprintf("# Topic %d\n", i)), false); err != nil {
			t.Fatal(err)
		}
	}
	for batch, want := range [][]string{{"topic/4.md", "topic/5.md", "topic/6.md"}, {}} {
		if _, err := Consolidate(context.Background(), c, nil); err != nil {
			t.Fatal(err)
		}
		s, err := loadConsolidationState(c)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(s.Pending, want) {
			t.Fatalf("batch %d: pending %v, want %v", batch, s.Pending, want)
		}
	}
	if err := v.Write("topic/6.md", []byte("# Changed manually\n"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := Consolidate(context.Background(), c, nil); err != nil {
		t.Fatal(err)
	}
	s, err := loadConsolidationState(c)
	if err != nil || s.Known["topic/6.md"] != noteHash("# Changed manually\n") || len(s.Pending) != 0 {
		t.Fatalf("manual edit not processed: %+v %v", s, err)
	}
	assertReviewed(t, c, 0)
}

func TestConsolidationReportsOversizedNotesWithoutBlockingSmallerWork(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	c.Learning.MaxInputBytes = 4096
	v, _ := vault.Open(c.Vault.Path)
	for path, body := range map[string]string{"a-big.md": "# Big\n" + strings.Repeat("x", 2200), "b-small.md": "# Small\n"} {
		if err := v.Write(path, []byte(body), false); err != nil {
			t.Fatal(err)
		}
	}
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil || !status.ConsolidationCompleted || !reflect.DeepEqual(status.ConsolidationOversized, []string{"a-big.md"}) {
		t.Fatalf("oversized note blocked smaller review: %+v %v", status, err)
	}
	s, err := loadConsolidationState(c)
	if err != nil || !reflect.DeepEqual(s.Pending, []string{"a-big.md"}) {
		t.Fatalf("lost oversized work: %+v %v", s, err)
	}
}

func TestConsolidationPublishesDespiteOversizedUnrelatedEvidence(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	c.Learning.MaxInputBytes = 4096
	writeLines(t, filepath.Join(c.Learning.Sources.Pi, "unrelated.jsonl"),
		piHeader("unrelated"), piMessage("u", "", "user", "Explain the import log", ""),
		piMessage("a", "u", "assistant", strings.Repeat("import log entry\n", 5000), "stop"))
	if err := (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error { return r.Scan(ConfiguredSources(c.Learning.Sources)) }); err != nil {
		t.Fatal(err)
	}
	v, err := vault.Open(c.Vault.Path)
	if err != nil {
		t.Fatal(err)
	}
	// This substantive note is searchable but too large for the selected batch.
	unrelated := "# Import history\n\n" + strings.Repeat("Import log summary.\n", 110) +
		"\n[Evidence](trailmix://session/pi/unrelated?turns=1)\n"
	if err := v.Write("import-history.md", []byte(unrelated), false); err != nil {
		t.Fatal(err)
	}
	result := correctedConsolidation()
	setResponse(t, response, result)
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil || !status.ConsolidationCompleted {
		t.Fatalf("unrelated evidence blocked consolidation: %+v (%v)", status, err)
	}
	body, err := v.Read("procedures/retry")
	if err != nil || string(body) != result.Changes[0].Content {
		t.Fatalf("evidence-backed correction not published: %q (%v)", body, err)
	}
	body, err = v.Read("import-history")
	if err != nil || string(body) != unrelated {
		t.Fatalf("unrelated note changed or unreadable: %v", err)
	}
}

func TestConsolidationResolvesRequestedEvidenceFromRelatedNote(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	c.Learning.MaxInputBytes = 4096
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
	const citation = "trailmix://session/pi/p?turns=2"
	v, err := vault.Open(c.Vault.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Write("retry-details.md", []byte("# Retry details\n\n"+strings.Repeat("Retry behavior.\n", 140)+"\n[Evidence]("+citation+")\n"), false); err != nil {
		t.Fatal(err)
	}
	request := response + ".request"
	setResponse(t, request, Result{Summary: "Check related retry evidence.", Changes: []Change{}, RequestEvidence: []string{citation}})
	result := correctedConsolidation()
	result.Changes[0].Content = "# Retry\n\nRetry only verified transient failures.\n\n[Evidence](trailmix://session/pi/p?turns=1,2)\n"
	result.Changes[0].Evidence = append(result.Changes[0].Evidence, Evidence{SessionID: "pi/p", Turn: 2})
	setResponse(t, response, result)
	script, err := os.ReadFile(c.Learning.Executable)
	if err != nil {
		t.Fatal(err)
	}
	marker := "result='" + response + "'"
	replacement := marker + "\n if ! grep -q '" + citation + "' evidence/index.json; then result='" + request + "'; fi"
	if err = os.WriteFile(c.Learning.Executable, []byte(strings.Replace(string(script), marker, replacement, 1)), 0700); err != nil {
		t.Fatal(err)
	}
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil || !status.ConsolidationCompleted {
		t.Fatalf("requested evidence did not unblock consolidation: %+v (%v)", status, err)
	}
	body, err := v.Read("procedures/retry")
	if err != nil || string(body) != result.Changes[0].Content {
		t.Fatalf("correction not published: %q (%v)", body, err)
	}
}

func TestWorkerReviewsSessionsDespiteUnpublishedConsolidationFailure(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	result := correctedConsolidation()
	result.Changes[0].Content += "\n[Evidence](trailmix://session/pi/p?turns=2)\n"
	result.Changes[0].Evidence = append(result.Changes[0].Evidence, Evidence{SessionID: "pi/p", Turn: 2})
	setResponse(t, response, result)
	if _, err := Consolidate(context.Background(), c, nil); err == nil || !strings.Contains(err.Error(), "new citation was not supplied") {
		t.Fatalf("unsupported correction was not rejected: %v", err)
	}
	status, err := RunOnce(context.Background(), c)
	if err == nil || status.ConsolidationError == "" || status.TurnsCompleted != 1 || status.TurnsRemaining != 0 {
		t.Fatalf("session learning did not finish while consolidation remained failed: %+v (%v)", status, err)
	}
	assertReviewed(t, c, 1)
	body, err := os.ReadFile(filepath.Join(c.Vault.Path, "procedures/retry.md"))
	if err != nil || !strings.Contains(string(body), "Incorrect broad rule") {
		t.Fatalf("unsupported correction changed the note: %q (%v)", body, err)
	}
}

func TestConsolidationBundleContainsOnlyCitedTurns(t *testing.T) {
	c, _ := consolidationFixture(t, "pi", "automatic")
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z", "2000-01-03T00:00:00Z")
	notes := map[string]string{"lesson.md": "# Lesson\n[Evidence](trailmix://session/pi/p?turns=1,3)\n[Overlap](trailmix://session/pi/p?turns=3)\n"}
	dir, hashes, err := consolidationBundle(c, notes, notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if len(hashes) != 2 {
		t.Fatalf("unexpected source count: %v", hashes)
	}
	b, err := os.ReadFile(filepath.Join(dir, "evidence/index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index map[string]struct {
		Files []string `json:"files"`
	}
	if err = json.Unmarshal(b, &index); err != nil {
		t.Fatal(err)
	}
	files := index["trailmix://session/pi/p?turns=1,3"].Files
	if len(files) != 2 || !reflect.DeepEqual(index["trailmix://session/pi/p?turns=3"].Files, files[1:]) {
		t.Fatalf("overlapping citations did not share a turn file: %+v", index)
	}
	var dates []string
	for _, file := range files {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		var turn Turn
		if err := json.Unmarshal(b, &turn); err != nil {
			t.Fatal(err)
		}
		dates = append(dates, turn.CompletedAt)
	}
	if !reflect.DeepEqual(dates, []string{"2000-01-01T00:00:00Z", "2000-01-03T00:00:00Z"}) {
		t.Fatalf("wrong evidence turns: %v", dates)
	}
}

func TestConsolidationExhaustionReportsHarnessFailure(t *testing.T) {
	c, _ := consolidationFixture(t, "pi", "automatic")
	if err := os.WriteFile(c.Learning.Executable, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	for i := 0; i < 4; i++ {
		_, err = Consolidate(context.Background(), c, nil)
	}
	if err == nil || !strings.Contains(err.Error(), "exhausted repair attempts") || !strings.Contains(err.Error(), "learning invocation failed") {
		t.Fatalf("exhaustion hid the call failure: %v", err)
	}
}

func TestConsolidationNamesInvalidEvidenceEntry(t *testing.T) {
	notes := map[string]string{"a.md": "# A\n"}
	for _, test := range []struct {
		bad  Evidence
		want string
	}{
		{Evidence{SessionID: "01a2", Turn: 3}, `a.md: evidence entry 2 has session_id "01a2" and turn 3`},
		{Evidence{SessionID: "pi/01a2"}, `a.md: evidence entry 2 has session_id "pi/01a2" and turn 0`},
	} {
		result := Result{Summary: "s", Completed: []string{"a.md"}, Changes: []Change{{Path: "a.md", Content: "# A\n", Evidence: []Evidence{{Note: "a.md"}, test.bad}}}}
		err := validateConsolidation(t.TempDir(), result, notes, notes)
		if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "HARNESS/NATIVE_ID") {
			t.Fatalf("unhelpful feedback: %v", err)
		}
	}
}

func TestConsolidationQualifiesBareEvidenceID(t *testing.T) {
	c, response := consolidationFixture(t, "pi", "automatic")
	result := correctedConsolidation()
	result.Changes[0].Evidence = []Evidence{{SessionID: "p", Turn: 1}}
	setResponse(t, response, result)
	status, err := Consolidate(context.Background(), c, nil)
	if err != nil || !status.ConsolidationCompleted {
		t.Fatalf("%+v %v", status, err)
	}
	p, err := loadProposal(c.Learning.StateDir, status.ConsolidationID)
	if err != nil || !reflect.DeepEqual(p.Result.Changes[0].Evidence, []Evidence{{SessionID: "pi/p", Turn: 1}}) {
		t.Fatalf("published evidence: %+v %v", p.Result.Changes, err)
	}
}

func TestQualifyEvidenceRequiresOneCitedMatch(t *testing.T) {
	const pi = "[Evidence](trailmix://session/pi/a?turns=1-2)\n"
	const codex = "[Evidence](trailmix://session/codex/a?turns=2)\n"
	for _, test := range []struct {
		name, content, id string
		turn              int
		want              string
	}{
		{"unique", pi, "a", 2, "pi/a"},
		{"repeated link", pi + "\n" + pi, "a", 2, "pi/a"},
		{"turn selects harness", pi + "\n" + codex, "a", 1, "pi/a"},
		{"ambiguous", pi + "\n" + codex, "a", 2, "a"},
		{"uncited session", pi, "b", 1, "b"},
		{"uncited turn", pi, "a", 3, "a"},
		{"wrong harness kept", pi, "codex/a", 1, "codex/a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			changes := []Change{{Path: "a.md", Content: test.content, Evidence: []Evidence{{SessionID: test.id, Turn: test.turn}}}}
			qualifyEvidence(changes)
			if got := changes[0].Evidence[0].SessionID; got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}
