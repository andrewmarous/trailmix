package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrewmarous/trailmix/vault"
)

const emptyRoot = "# Memory map\n\n[[navigation/recent]]\n\nUse search for topics omitted here.\n"

func navigationResult() Result {
	evidence := []Evidence{{Note: "procedures/retry.md"}}
	return Result{Summary: "Map retry knowledge.", Changes: []Change{
		{Path: "navigation/index.md", Content: "# Memory map\n\n- [[navigation/ops]] — Operations.\n- [[navigation/recent]] — Recent lessons.\n\nSearch for topics omitted here.\n", Evidence: evidence},
		{Path: "navigation/ops.md", Content: "# Operations\n\n- [[navigation/ops/reliability]] — Failure handling.\n", Evidence: evidence},
		{Path: "navigation/ops/reliability.md", Content: "# Reliability\n\n- [[procedures/retry]] — Retrying transient failures.\n", Evidence: evidence},
	}}
}
func TestNavigationBootstrapPolicyAndProgress(t *testing.T) {
	for _, policy := range []string{"automatic", "proposals"} {
		t.Run(policy, func(t *testing.T) {
			c, _ := workerFixture(t, "pi", policy)
			v, _ := vault.Open(c.Vault.Path)
			if err := os.Remove(filepath.Join(c.Vault.Path, "navigation/index.md")); err != nil {
				t.Fatal(err)
			}
			if err := v.Write("procedures/retry.md", []byte("# Retry\n\nRetry transient failures.\n"), false); err != nil {
				t.Fatal(err)
			}
			setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), navigationResult())
			s, err := RunOnce(context.Background(), c)
			if err != nil {
				t.Fatal(err)
			}
			if policy == "proposals" {
				if s.Status != "awaiting_approval" || !strings.HasPrefix(s.NavigationID, "navigation-") {
					t.Fatalf("%+v", s)
				}
				if err = os.Remove(c.Learning.Executable); err != nil {
					t.Fatal(err)
				}
				again, e := RunOnce(context.Background(), c)
				if e != nil || again.NavigationID != s.NavigationID {
					t.Fatalf("%+v %v", again, e)
				}
				if err = ApplyProposal(c, s.NavigationID); err != nil {
					t.Fatal(err)
				}
				// Bootstrap acceptance must not inventory or review sessions.
				if err = (Store{Dir: c.Learning.StateDir}).Transaction(func(r *Registry) error {
					if len(r.Runs) != 0 || len(r.Sessions) != 1 || r.Sessions[0].ReviewedTurns != 0 {
						t.Fatalf("navigation altered review progress: %+v", r)
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			} else {
				assertReviewed(t, c, 1)
			}
			body, e := v.Read("navigation/index")
			if e != nil || string(body) != navigationResult().Changes[0].Content {
				t.Fatalf("%s %v", body, e)
			}
		})
	}
}
func TestNavigationFailureRetainsLessonsAndRetriesBeforeLearning(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	setResponse(t, response, lessonResult())
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("unrelated/note", []byte("# Unrelated\n\nDo not select for a retry-map update.\n"), false); err != nil {
		t.Fatal(err)
	}
	navResponse := filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json")
	bad := navigationResult()
	bad.Changes[0].Content = "# Map\n" + strings.Repeat("x", 4096)
	setResponse(t, navResponse, bad)
	s, err := RunOnce(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "4096") || s.TurnsCompleted != 1 || s.Status != "failed" {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 1)
	if body, e := v.Read("procedures/retry"); e != nil || string(body) != lessonResult().Changes[0].Content {
		t.Fatalf("%s %v", body, e)
	}
	setResponse(t, navResponse, navigationResult())
	// With no new turns, pending navigation must still finish.
	s, err = RunOnce(context.Background(), c)
	if err != nil || s.Status != "no_work" {
		t.Fatalf("%+v %v", s, err)
	}
	body, e := v.Read("navigation/index")
	if e != nil || string(body) != navigationResult().Changes[0].Content {
		t.Fatalf("%s %v", body, e)
	}
	input, e := os.ReadFile(filepath.Join(filepath.Dir(c.Learning.Executable), "input.json"))
	if e != nil {
		t.Fatal(e)
	}
	var request struct {
		Notes   map[string]string `json:"existing_notes"`
		Changed []string          `json:"changed_notes"`
	}
	if e = json.Unmarshal(input[strings.LastIndexByte(string(input), '\n')+1:], &request); e != nil {
		t.Fatal(e)
	}
	if request.Notes["procedures/retry.md"] != lessonResult().Changes[0].Content || len(request.Notes) != 2 || len(request.Changed) != 1 || request.Changed[0] != "procedures/retry.md" {
		t.Fatalf("wrong incremental evidence: %+v", request)
	}
	state, e := loadNavigationState(c)
	if e != nil || state.Dirty || state.ProposalID != "" {
		t.Fatalf("%+v %v", state, e)
	}
}
func TestNavigationEmptyVaultAndPartialPublication(t *testing.T) {
	for _, h := range []string{"pi", "codex", "claude"} {
		t.Run(h, func(t *testing.T) {
			c, _ := workerFixture(t, h, "automatic")
			c.Learning.Sources.Pi = ""
			if err := os.Remove(filepath.Join(c.Vault.Path, navigationRoot)); err != nil {
				t.Fatal(err)
			}
			result := Result{Summary: "Create empty-vault map.", Changes: []Change{{Path: navigationRoot, Content: emptyRoot, Evidence: []Evidence{}}}}
			setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), result)
			s, err := RunOnce(context.Background(), c)
			if err != nil || s.Status != "no_work" {
				t.Fatalf("%+v %v", s, err)
			}
			v, _ := vault.Open(c.Vault.Path)
			body, e := v.Read(navigationRoot)
			if e != nil || string(body) != result.Changes[0].Content {
				t.Fatalf("%s %v", body, e)
			}
		})
	}
	c, _ := workerFixture(t, "pi", "proposals")
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("procedures/retry", []byte("# Retry\n\nVerified.\n"), false); err != nil {
		t.Fatal(err)
	}
	result := navigationResult()
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), result)
	s, err := BuildNavigation(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a process stopping after the first note write.
	if err = v.Write(navigationRoot, []byte(result.Changes[0].Content), true); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(c.Learning.Executable); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.NavigationID); err != nil {
		t.Fatal(err)
	}
	body, e := v.Read("navigation/ops/reliability")
	if e != nil || string(body) != result.Changes[2].Content {
		t.Fatalf("%s %v", body, e)
	}
	links, e := v.Navigate(navigationRoot)
	if e != nil || len(links.Outgoing) != 2 || links.Outgoing[0].Path != "navigation/ops.md" {
		t.Fatalf("%+v %v", links, e)
	}
}

func TestNavigationRejectsSymlinkDirectoriesWithoutWritingThrough(t *testing.T) {
	for _, which := range []string{"vault", "state"} {
		t.Run(which, func(t *testing.T) {
			c, _ := workerFixture(t, "pi", "automatic")
			outside := t.TempDir()
			link := filepath.Join(t.TempDir(), "linked")
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			if which == "vault" {
				c.Vault.Path = link
			} else {
				c.Learning.StateDir = link
			}
			if _, err := BuildNavigation(context.Background(), c); err == nil {
				t.Fatal("symlink accepted")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 0 {
				t.Fatalf("wrote through symlink: %v %v", entries, err)
			}
		})
	}
	c, _ := workerFixture(t, "pi", "automatic")
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), Result{Summary: "Refresh map.", Changes: []Change{{Path: navigationRoot, Content: emptyRoot, Evidence: []Evidence{}}}})
	if _, err := BuildNavigation(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	v, _ := vault.Open(c.Vault.Path)
	body, err := v.Read(navigationRoot)
	if err != nil || string(body) != emptyRoot {
		t.Fatalf("%s %v", body, err)
	}
}

func TestNavigationTimeoutRetainsCauseAndPendingWork(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	c.Learning.Timeout = "1s"
	if err := os.WriteFile(c.Learning.Executable, []byte("#!/bin/sh\nsleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := BuildNavigation(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") || s.Status != "failed" || s.NavigationID == "" {
		t.Fatalf("%+v %v", s, err)
	}
	// A failed generation keeps its pending maintenance but releases the proposal
	// ID, so lesson publication is not blocked by navigation.
	state, e := loadNavigationState(c)
	if e != nil || !state.Dirty || state.ProposalID != "" {
		t.Fatalf("%+v %v", state, e)
	}
}

func TestNavigationFailureDoesNotStopLearning(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
	if err := writeJSON(navigationStatePath(c), navigationState{Vault: c.Vault.Path, Dirty: true, Pending: []string{}, Version: navigationVersion}); err != nil {
		t.Fatal(err)
	}
	setResponse(t, response, Result{Summary: "No reusable lesson.", Changes: []Change{}})
	bad := navigationResult()
	bad.Changes[0].Content = "# Memory map\n\n[[missing/page]]\n"
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), bad)
	s, err := RunOnce(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "missing/page") || s.BatchesCompleted != 2 || s.TurnsRemaining != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 2)
	state, e := loadNavigationState(c)
	if e != nil || !state.Dirty || state.ProposalID != "" {
		t.Fatalf("%+v %v", state, e)
	}
}

func TestNavigationApprovalBlocksLaterBatches(t *testing.T) {
	c, response := workerFixture(t, "pi", "proposals")
	timedPi(t, filepath.Join(c.Learning.Sources.Pi, "pi.jsonl"), "p", "2000-01-01T00:00:00Z", "2000-01-02T00:00:00Z")
	setResponse(t, response, lessonResult())
	s, err := RunOnce(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.RunID); err != nil {
		t.Fatal(err)
	}
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), navigationResult())
	s, err = RunOnce(context.Background(), c)
	if err != nil || s.Status != "awaiting_approval" || s.NavigationID == "" {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 1)
	if err = ApplyProposal(c, s.NavigationID); err != nil {
		t.Fatal(err)
	}
	assertReviewed(t, c, 1)
	// No-op learning on the remaining turn completes without creating a proposal.
	c.Learning.Publication = "automatic"
	setResponse(t, response, Result{Summary: "No reusable lesson.", Changes: []Change{}})
	s, err = RunOnce(context.Background(), c)
	if err != nil || s.Status != "completed" || s.TurnsCompleted != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 2)
}

func TestNavigationRejectsUnsafeChangesAndChangedSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Result)
		want   string
	}{
		{"outside", func(r *Result) { r.Changes[0].Path = "procedures/retry.md" }, "only change navigation/"},
		{"topic size", func(r *Result) {
			r.Changes = append(r.Changes, Change{Path: "navigation/topic.md", Content: "# Topic\n" + strings.Repeat("x", 8192), Evidence: []Evidence{{Note: "procedures/retry.md"}}})
		}, "8192"},
		{"evidence", func(r *Result) { r.Changes[0].Evidence = []Evidence{{Note: "missing.md"}} }, "invalid navigation evidence"},
		{"broken link", func(r *Result) { r.Changes[0].Content = "# Map\n\n[[missing/page]]\n" }, "links invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := workerFixture(t, "pi", "automatic")
			v, _ := vault.Open(c.Vault.Path)
			if err := v.Write("procedures/retry", []byte("# Retry\n\nVerified.\n"), false); err != nil {
				t.Fatal(err)
			}
			result := navigationResult()
			tc.mutate(&result)
			setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), result)
			_, err := BuildNavigation(context.Background(), c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
			body, e := v.Read("procedures/retry")
			if e != nil || string(body) != "# Retry\n\nVerified.\n" {
				t.Fatalf("%s %v", body, e)
			}
		})
	}
	c, _ := workerFixture(t, "pi", "proposals")
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("procedures/retry", []byte("# Retry\n\nBefore.\n"), false); err != nil {
		t.Fatal(err)
	}
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), navigationResult())
	s, err := BuildNavigation(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err = v.Write("procedures/retry", []byte("# Retry\n\nAfter.\n"), true); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.NavigationID); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("%v", err)
	}
	body, e := v.Read("navigation/index")
	if e != nil || string(body) != "# Memory map\n\nUse search to find relevant notes.\n" {
		t.Fatalf("%s %v", body, e)
	}
	if err = DiscardNavigation(c, s.NavigationID); err != nil {
		t.Fatal(err)
	}
	if err = ApplyProposal(c, s.NavigationID); err == nil {
		t.Fatal("discarded proposal accepted")
	}
	// A scheduled invocation regenerates pending navigation from the newer source.
	s, err = RunOnce(context.Background(), c)
	if err != nil || s.Status != "awaiting_approval" {
		t.Fatalf("%+v %v", s, err)
	}
	if err = ApplyProposal(c, s.NavigationID); err != nil {
		t.Fatal(err)
	}
	body, e = v.Read("procedures/retry")
	if e != nil || string(body) != "# Retry\n\nAfter.\n" {
		t.Fatalf("%s %v", body, e)
	}
}

func TestNavigationEnforcesTwoLevelStructure(t *testing.T) {
	many := "# Reliability\n\n" + strings.Repeat("- [[procedures/retry]] — Retrying.\n", navigationMaxLinks+1)
	for _, tc := range []struct {
		name string
		page Change
		want string
	}{
		{"third level", Change{Path: "navigation/ops/reliability/deep.md", Content: "# Deep\n"}, "outside the structure"},
		{"root links note", Change{Path: navigationRoot, Content: "# Map\n\n[[navigation/recent]]\n[[procedures/retry]]\n"}, "root may link only"},
		{"root omits recent", Change{Path: navigationRoot, Content: "# Map\n\n[[navigation/ops]]\n"}, "must link navigation/recent.md"},
		{"domain links note", Change{Path: "navigation/ops.md", Content: "# Ops\n\n[[procedures/retry]]\n"}, "may link only its area maps"},
		{"too many links", Change{Path: "navigation/ops/reliability.md", Content: many}, "Split it into sibling area maps"},
		{"long description", Change{Path: "navigation/ops/reliability.md", Content: "# Reliability\n\n- [[procedures/retry]] — " + strings.Repeat("status ", 30) + "\n"}, "link line exceeds"},
		{"recent is generated", Change{Path: navigationRecent, Content: "# Recent\n"}, "outside the structure"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := navigationResult()
			r.Changes = slices.DeleteFunc(r.Changes, func(ch Change) bool { return ch.Path == tc.page.Path })
			tc.page.Evidence = []Evidence{{Note: "procedures/retry.md"}}
			r.Changes = append(r.Changes, tc.page)
			err := validateNavigation(r, map[string]string{"procedures/retry.md": "# Retry\n"}, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v", err)
			}
		})
	}
	// A full rebuild must not leave an old-format page behind.
	notes := map[string]string{"procedures/retry.md": "# Retry\n", "navigation/old.md": "# Old\n\n[[procedures/retry]]\n"}
	if err := validateNavigation(navigationResult(), notes, true); err == nil || !strings.Contains(err.Error(), "existing map must be rewritten") {
		t.Fatalf("%v", err)
	}
	if err := validateNavigation(navigationResult(), notes, false); err != nil {
		t.Fatal(err)
	}
}

func TestNavigationRepairsInvalidMapsWithFeedback(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	v, _ := vault.Open(c.Vault.Path)
	if err := v.Write("procedures/retry", []byte("# Retry\n\nVerified.\n"), false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(c.Learning.Executable)
	bad := navigationResult()
	bad.Changes[0].Content = "# Map\n\n[[navigation/ops]]\n"
	setResponse(t, filepath.Join(dir, "bad.json"), bad)
	setResponse(t, filepath.Join(dir, "good.json"), navigationResult())
	script := "#!/bin/sh\ncat > '" + filepath.Join(dir, "req") + "'\nif grep -q 'must link navigation/recent.md' '" + filepath.Join(dir, "req") + "'; then cat '" + filepath.Join(dir, "good.json") + "'; else cat '" + filepath.Join(dir, "bad.json") + "'; fi\n"
	if err := os.WriteFile(c.Learning.Executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildNavigation(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	body, err := v.Read(navigationRoot)
	if err != nil || string(body) != navigationResult().Changes[0].Content {
		t.Fatalf("%s %v", body, err)
	}
}

func TestNavigationMigrationIsExplicitAndRecentListsNewLessons(t *testing.T) {
	c, response := workerFixture(t, "pi", "automatic")
	if err := writeJSON(navigationStatePath(c), navigationState{Vault: c.Vault.Path, Pending: []string{}}); err != nil {
		t.Fatal(err)
	}
	setResponse(t, response, lessonResult())
	setResponse(t, filepath.Join(filepath.Dir(c.Learning.Executable), "navigation-response.json"), navigationResult())
	// Scheduled learning publishes the lesson but leaves old maps for an explicit rebuild.
	s, err := RunOnce(context.Background(), c)
	if err == nil || !strings.Contains(err.Error(), "tmix learning navigation build") || s.TurnsCompleted != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	assertReviewed(t, c, 1)
	v, _ := vault.Open(c.Vault.Path)
	if body, e := v.Read(navigationRoot); e != nil || string(body) != "# Memory map\n\nUse search to find relevant notes.\n" {
		t.Fatalf("%s %v", body, e)
	}
	recent, e := v.Read(navigationRecent)
	if e != nil || !strings.Contains(string(recent), "Retry transient failures: `procedures/retry.md`") {
		t.Fatalf("%s %v", recent, e)
	}

	if _, err = BuildNavigation(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	state, e := loadNavigationState(c)
	if e != nil || state.Version != navigationVersion || len(state.Recent) != 1 {
		t.Fatalf("%+v %v", state, e)
	}

	// Edits are not new lessons, and the list keeps only the newest entries.
	if err = recordRecent(c, []Change{{Path: "procedures/retry.md", Content: "# Edited\n"}}, map[string]string{"procedures/retry.md": "hash"}); err != nil {
		t.Fatal(err)
	}
	for i := range navigationMaxRecent + 1 {
		name := fmt.Sprintf("procedures/n%d.md", i)
		if err = recordRecent(c, []Change{{Path: name, Content: "# N\n"}}, map[string]string{name: ""}); err != nil {
			t.Fatal(err)
		}
	}
	state, _ = loadNavigationState(c)
	if len(state.Recent) != navigationMaxRecent || state.Recent[0].Path != fmt.Sprintf("procedures/n%d.md", navigationMaxRecent) {
		t.Fatalf("%+v", state.Recent)
	}
}

// Routine updates must not resend notes that the maps already describe, but the
// model must still be able to keep or move their links.
func TestNavigationUpdateSendsOnlyMapsAndChangedNotes(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	v, _ := vault.Open(c.Vault.Path)
	notes := map[string]string{
		"procedures/retry.md":   "# Retry\n\nLINKEDBODY\n",
		"procedures/backoff.md": "# Backoff\n\nCHANGEDBODY\n",
	}
	for _, ch := range navigationResult().Changes {
		notes[ch.Path] = ch.Content
	}
	for path, body := range notes {
		if err := v.Write(path, []byte(body), true); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeRecent(c, nil); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(navigationStatePath(c), navigationState{Vault: c.Vault.Path, Dirty: true, Pending: []string{"procedures/backoff.md"}, Version: navigationVersion}); err != nil {
		t.Fatal(err)
	}
	// The new area cites and links only the note whose text was not supplied.
	moved := Result{Summary: "Split reliability.", Changes: []Change{
		{Path: "navigation/ops.md", Content: "# Operations\n\n- [[navigation/ops/reliability]] — Failure handling.\n- [[navigation/ops/retries]] — Retrying.\n", Evidence: []Evidence{{Note: "procedures/backoff.md"}}},
		{Path: "navigation/ops/reliability.md", Content: "# Reliability\n\n- [[procedures/backoff]] — Retry delays.\n", Evidence: []Evidence{{Note: "procedures/backoff.md"}}},
		{Path: "navigation/ops/retries.md", Content: "# Retries\n\n- [[procedures/retry]] — Retrying transient failures.\n", Evidence: []Evidence{{Note: "procedures/retry.md"}}},
	}}
	dir := filepath.Dir(c.Learning.Executable)
	setResponse(t, filepath.Join(dir, "navigation-response.json"), moved)
	status := JobStatus{}
	if err := maintainNavigation(context.Background(), c, &status, false); err != nil {
		t.Fatal(err)
	}
	input, err := os.ReadFile(filepath.Join(dir, "input.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(input); strings.Contains(s, "LINKEDBODY") || !strings.Contains(s, "CHANGEDBODY") || !strings.Contains(s, "Failure handling.") {
		t.Fatalf("wrong navigation input: %s", s)
	}
	if body, err := v.Read("navigation/ops/retries"); err != nil || string(body) != moved.Changes[2].Content {
		t.Fatalf("%s %v", body, err)
	}
}
