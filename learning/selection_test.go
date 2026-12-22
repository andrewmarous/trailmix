package learning

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/andrewmarous/trailmix/config"
	"github.com/andrewmarous/trailmix/vault"
)

func writeNotes(t *testing.T, c config.Config, notes map[string]string) {
	t.Helper()
	v, _ := vault.Open(c.Vault.Path)
	for path, body := range notes {
		if err := v.Write(path, []byte(body), true); err != nil {
			t.Fatal(err)
		}
	}
}

func userPacket(messages ...string) []Packet {
	turn := Turn{ID: "1"}
	for _, message := range messages {
		content, _ := json.Marshal(message)
		turn.Events = append(turn.Events, Event{Role: "user", Content: content})
	}
	return []Packet{{SessionID: "pi/p", FromTurn: 1, ThroughTurn: 1, Turns: []Turn{turn}}}
}

func selectedPaths(t *testing.T, c config.Config, packets []Packet) []string {
	t.Helper()
	c.Retrieval.Model = ""
	var status JobStatus
	notes, _, err := selectNotes(context.Background(), c, &status, packets)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status.RetrievalFallback, "retrieval.model") {
		t.Fatalf("missing model was not reported: %q", status.RetrievalFallback)
	}
	paths := []string{}
	for path := range notes {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths
}

func TestSelectedNotesFollowSessionTopics(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	writeNotes(t, c, map[string]string{
		"procedures/kiln.md":      "# Kiln\n\nPreheat the kiln.\n",
		"procedures/loom.md":      "# Loom\n\nThread the loom.\n",
		"procedures/anvil.md":     "# Anvil\n\nStrike the anvil.\n",
		"navigation/pottery.md":   "# Pottery\n\n- [[procedures/kiln.md]] — Firing.\n",
		"navigation/metalwork.md": "# Metalwork\n\n- [[procedures/anvil.md]] — Forging.\n",
		"navigation/recent.md":    "# Recent\n\n- [[procedures/kiln.md]]\n",
	})
	for _, test := range []struct {
		packets []Packet
		want    []string
	}{
		{userPacket("zeppelin"), []string{}},
		{userPacket("kiln"), []string{"navigation/pottery.md", "procedures/kiln.md"}},
		{userPacket("kiln", "loom"), []string{"navigation/pottery.md", "procedures/kiln.md", "procedures/loom.md"}},
	} {
		if got := selectedPaths(t, c, test.packets); !slices.Equal(got, test.want) {
			t.Fatalf("selected %v, want %v", got, test.want)
		}
	}
}

func TestReviewQueriesNameRepositoryAndMentionedFiles(t *testing.T) {
	packets := userPacket("fix it")
	packets[0].CWD = "/work/shop"
	packets[0].Turns[0].Events = append(packets[0].Turns[0].Events, Event{Role: "assistant", Content: json.RawMessage(`[{"type":"text","text":"Edited:\ncart/total.go"}]`)})
	if got, want := reviewQueries(packets), []string{"shop cart/total.go", "fix it"}; !slices.Equal(got, want) {
		t.Fatalf("queries %q, want %q", got, want)
	}
}

func TestReviewSeesExistingNoteBeforeReplacingIt(t *testing.T) {
	c, resultFile := workerFixture(t, "pi", "automatic")
	writeNotes(t, c, map[string]string{"procedures/retry.md": "# Backoff\n\nzeppelin\n"})
	setResponse(t, resultFile, lessonResult())
	s, err := RunOnce(context.Background(), c)
	if err != nil || s.TurnsCompleted != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	v, _ := vault.Open(c.Vault.Path)
	if body, _ := v.Read("procedures/retry.md"); !strings.Contains(string(body), "verified transient") {
		t.Fatalf("lesson was not published: %s", body)
	}
}

func TestSelectionFailureSkipsReview(t *testing.T) {
	c, _ := workerFixture(t, "pi", "automatic")
	c.Retrieval.StateDir = filepath.Join(c.Vault.Path, "index")
	if _, err := RunOnce(context.Background(), c); err == nil || !strings.Contains(err.Error(), "select notes for review") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(c.Vault.Path), "input.json")); !os.IsNotExist(err) {
		t.Fatalf("model was called without selected notes: %v", err)
	}
	assertReviewed(t, c, 0)
}
