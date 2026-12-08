// Package guide supplies the canonical agent-facing documents.
package guide

import _ "embed"

// Text is the command reference printed by tmix instructions.
//
//go:embed operating-guide.md
var Text string

// Skill is the workflow guide printed by tmix skill show.
//
//go:embed skill.md
var Skill string

// Stub is the installed SKILL.md. It loads Skill from the binary, so upgrading
// tmix updates agent guidance without rewriting the user's skill directories.
// Change it rarely: every change marks installed copies as outdated.
//
//go:embed stub.md
var Stub string

// StubMarker identifies skill files installed by tmix.
const StubMarker = "trailmix-stub:"
