package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/andrewmarous/trailmix/guide"
)

func TestSkillLifecycle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, dir := range []string{".claude", ".pi"} {
		if err := os.Mkdir(filepath.Join(home, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	skill := func(args ...string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		if err := run(append([]string{"skill"}, args...), strings.NewReader(""), &out, &diagnostics); err != nil {
			t.Fatalf("skill %v: %v (%s)", args, err, &diagnostics)
		}
		return out.String()
	}
	claude := filepath.Join(home, ".claude/skills/trailmix")
	shared := filepath.Join(home, ".agents/skills/trailmix")

	if got := skill("show"); got != guide.Skill {
		t.Fatalf("show printed %q", got)
	}
	if got := skill("setup", "--dry-run"); !strings.Contains(got, "would be created") {
		t.Fatalf("dry run: %s", got)
	}
	if _, err := os.Stat(claude); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote %s: %v", claude, err)
	}

	skill("setup")
	for _, dir := range []string{claude, shared} {
		data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		if err != nil || string(data) != guide.Stub {
			t.Fatalf("%s: %v %q", dir, err, data)
		}
	}
	if got := skill("status"); strings.Count(got, ": current") != 2 {
		t.Fatalf("status after setup: %s", got)
	}

	// An older stub is refreshed; a user's own skill is left alone without --force.
	os.WriteFile(filepath.Join(claude, "SKILL.md"), []byte("old\n"+guide.StubMarker+" \"0\"\n"), 0644)
	own := []byte("# my own trailmix skill\n")
	os.WriteFile(filepath.Join(shared, "SKILL.md"), own, 0644)
	got := skill("setup")
	if !strings.Contains(got, claude+" (claude): updated") || !strings.Contains(got, "conflict") {
		t.Fatalf("setup over old and foreign skills: %s", got)
	}
	if data, _ := os.ReadFile(filepath.Join(shared, "SKILL.md")); !bytes.Equal(data, own) {
		t.Fatalf("setup replaced a foreign skill without --force: %q", data)
	}

	skill("remove")
	if _, err := os.Stat(claude); !os.IsNotExist(err) {
		t.Fatalf("remove kept %s: %v", claude, err)
	}
	if data, _ := os.ReadFile(filepath.Join(shared, "SKILL.md")); !bytes.Equal(data, own) {
		t.Fatalf("remove deleted a foreign skill: %q", data)
	}

	skill("setup", "--force", "--agent", "pi")
	if data, _ := os.ReadFile(filepath.Join(shared, "SKILL.md")); string(data) != guide.Stub {
		t.Fatalf("--force did not replace: %q", data)
	}
}
