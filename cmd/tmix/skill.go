package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/andrewmarous/trailmix/guide"
)

const skillUsage = `Usage: tmix skill COMMAND
  show                          Print the workflow guide that the installed skill loads
  status [--project]            Report installed skill stubs
  setup  [--agent A] [--project] [--dry-run] [--force]
                                Install the skill stub into detected agents
  remove [--agent A] [--project] [--dry-run]
                                Remove skill stubs that tmix installed
Agents: claude, codex, opencode, pi. Without --agent, use agents found in HOME.
`

// skillAgent maps an agent to the skills directory it reads, relative to HOME
// or to the project with --project. Codex, OpenCode, and Pi share .agents/skills.
type skillAgent struct{ name, detect, dir string }

var skillAgents = []skillAgent{
	{"claude", ".claude", ".claude/skills"},
	{"codex", ".codex", ".agents/skills"},
	{"opencode", ".config/opencode", ".agents/skills"},
	{"pi", ".pi", ".agents/skills"},
}

func runSkill(args []string, home string, out io.Writer, diagnostics io.Writer) error {
	if len(args) == 0 || args[0] == "help" {
		_, err := io.WriteString(out, skillUsage)
		return err
	}
	command := args[0]
	if command == "show" {
		if len(args) != 1 {
			return fmt.Errorf("skill show takes no arguments")
		}
		_, err := io.WriteString(out, guide.Skill)
		return err
	}
	if command != "status" && command != "setup" && command != "remove" {
		return fmt.Errorf("unknown skill command %q\n%s", command, skillUsage)
	}

	flags := flag.NewFlagSet("skill "+command, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var agents []string
	if command != "status" {
		flags.Func("agent", "use only this agent (repeatable)", func(v string) error {
			for _, a := range skillAgents {
				if a.name == v {
					agents = append(agents, v)
					return nil
				}
			}
			return fmt.Errorf("unknown agent %q", v)
		})
	}
	project := flags.Bool("project", false, "use the current directory instead of HOME")
	dryRun, force := new(bool), new(bool)
	if command != "status" {
		dryRun = flags.Bool("dry-run", false, "report changes without making them")
	}
	if command == "setup" {
		force = flags.Bool("force", false, "replace a trailmix skill that tmix did not install")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("skill %s takes no positional arguments", command)
	}

	base := home
	if *project {
		var err error
		if base, err = os.Getwd(); err != nil {
			return err
		}
	}
	// Group selected agents by the directory they share so each is written once.
	var dirs []string
	users := map[string][]string{}
	for _, a := range skillAgents {
		if len(agents) > 0 && !slices.Contains(agents, a.name) {
			continue
		}
		if len(agents) == 0 {
			if _, err := os.Stat(filepath.Join(home, a.detect)); err != nil {
				continue
			}
		}
		dir := filepath.Join(base, a.dir, "trailmix")
		if users[dir] == nil {
			dirs = append(dirs, dir)
		}
		users[dir] = append(users[dir], a.name)
	}
	if len(dirs) == 0 {
		return fmt.Errorf("no supported agents found in %s; select one with --agent", home)
	}

	for _, dir := range dirs {
		state, err := skillState(dir)
		if err != nil {
			return err
		}
		label := fmt.Sprintf("%s (%s)", dir, strings.Join(users[dir], ", "))
		change := state
		switch {
		case command == "setup" && state == "current":
			change = "unchanged"
		case command == "setup" && state == "conflict" && !*force:
			change = "conflict: not installed by tmix; use --force to replace"
		case command == "setup":
			change = map[string]string{"missing": "created", "outdated": "updated", "conflict": "replaced"}[state]
			if !*dryRun {
				err = installSkill(dir, state == "conflict")
			}
		case command == "remove" && (state == "current" || state == "outdated"):
			change = "removed"
			if !*dryRun {
				err = removeSkill(dir)
			}
		case command == "remove":
			change = "skipped: " + state
		}
		if err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
		if *dryRun {
			change = "would be " + change
		}
		if _, err := fmt.Fprintf(out, "%s: %s\n", label, change); err != nil {
			return err
		}
	}
	return nil
}

// skillState reports missing, current, outdated (an older tmix stub), or
// conflict (anything tmix did not install, including symlinks).
func skillState(dir string) (string, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "conflict", nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	if len(entries) != 1 || entries[0].Name() != "SKILL.md" || !entries[0].Type().IsRegular() {
		return "conflict", nil
	}
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", err
	}
	switch {
	case string(data) == guide.Stub:
		return "current", nil
	case strings.Contains(string(data), guide.StubMarker):
		return "outdated", nil
	}
	return "conflict", nil
}

func installSkill(dir string, replace bool) error {
	if replace {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".SKILL.md-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(guide.Stub); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "SKILL.md"))
}

func removeSkill(dir string) error {
	if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
		return err
	}
	return os.Remove(dir)
}
