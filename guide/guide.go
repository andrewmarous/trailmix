// Package guide supplies the canonical agent-facing documents.
package guide

import _ "embed"

// Text is the command reference printed by tmix instructions.
//
//go:embed operating-guide.md
var Text string

// Skill is the workflow body of the distributed trailmix skill.
//
//go:embed skill.md
var Skill string
