// Command gendocs writes the distributed skill stub or checks it for drift.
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
	content := guide.Stub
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
