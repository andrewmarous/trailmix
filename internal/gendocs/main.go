// Command gendocs generates the distributed skill or checks it for drift.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"

	"github.com/andrewmarous/trailmix/guide"
)

const path = "skills/trailmix/SKILL.md"

func main() {
	check := flag.Bool("check", false, "check generated documents without writing")
	flag.Parse()
	content := "---\nname: trailmix\ndescription: Use before almost any task. Check Trailmix learning health, then search shared memory for prior decisions, preferences, procedures, and lessons. Save or correct notes only on explicit user request.\n---\n\n<!-- Generated from guide/skill.md by make docs; do not edit this copy. -->\n\n" + guide.Skill
	if *check {
		existing, err := os.ReadFile(path)
		must(err)
		if !bytes.Equal(existing, []byte(content)) {
			must(fmt.Errorf("%s is stale; run make docs", path))
		}
		return
	}
	must(os.WriteFile(path, []byte(content), 0644))
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
