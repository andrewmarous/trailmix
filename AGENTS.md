# Contributor instructions

These instructions govern development of Trailmix. Repository-local engineering skills live in `.agents/skills/` and are not product features.
The distributed product skill remains in `skills/trailmix/`.

## Engineering workflow

- Before proposing or implementing code changes, read `tmix read preferences/development` when available. Use current code to verify remembered claims.
- For code changes, read `.agents/skills/ponytail/SKILL.md` and use `full` mode.
- For unfamiliar subsystems or cross-package changes, use `.agents/skills/how/SKILL.md` before implementation.
- For bugs with a cheap local reproduction, use `.agents/skills/tdd/SKILL.md`.
- When adding or changing tests, read `.agents/skills/principle-test-behavior-not-implementation/SKILL.md`.
- Before completing changed behavior, use `.agents/skills/verify-trailmix/SKILL.md`.
- For requested code reviews, use `.agents/skills/ponytail-review/SKILL.md`.
- For changes to publication safety, filesystem boundaries, persistent state, or concurrency, use `.agents/skills/interrogate/SKILL.md`.
- For requested code simplification, use `.agents/skills/deslop/SKILL.md`. For prose cleanup, use `.agents/skills/unslop/SKILL.md`.
- For long or unattended work, use `.agents/skills/show-me-your-work/SKILL.md`. Keep decision trails local unless requested as committed evidence.

### Skill overrides

These repository rules take precedence over imported skill defaults:

- Inherit the current model for delegates. Use two independent delegates for `interrogate` when available. Report the lack of model diversity.
- Cross-family reviews require available models and explicit user selection. Never switch providers or create unrelated PRs as a fallback.
- Without a delegation tool, perform a local review and report that it is not independent. Skip unavailable cross-family trail reviews explicitly.
- The workflow above explicitly requests the named skills at those task boundaries. Preserve manual invocation elsewhere.
- Apply skills only within the requested scope. Lessons do not authorize unrelated edits, new tooling, or memory writes.
- Memory writes require explicit permission, except within the configured learning worker's publication authorization described in `tmix instructions`.
- Obtain approval before paid model calls, deployments, destructive actions, or changes to the user's scheduler and global state.

Sources, licenses, and update procedure: `.agents/skills/UPSTREAM.md`.

## Repository contracts

- Preserve unrelated working-tree changes. Read callers and existing tests before changing interfaces.
- Use Go's standard library and existing dependencies first. Format changed Go files with `gofmt`.
- Use temporary vaults, configuration directories, and learning registries for checks. Keep tests independent of personal transcripts and credentials.
- Preserve safe paths, note locking, publication baselines, review progress, and explicit authorization boundaries.
- Keep shell changes compatible with their declared interpreter. Run `bash -n` on changed Bash scripts.
- Report commands, results, and unavailable checks. Distinguish execution success from model-output quality.

## Issue tracking

Use Beads Rust (`br`) for engineering issues. Trailmix remains the memory store.
For installation, fresh clones, or sync recovery, read [the setup guide](docs/issue-tracking.md).

- For engineering work, inspect the relevant issue with `br show <id> --json`.
  Use `br ready --json` to find unblocked work, not as authorization to expand scope.
- Check existing issues before creating another. Include reproduction evidence and acceptance criteria for bugs.
- Claim approved work with `br update <id> --claim`.
  Claims apply to the local database. Coordinate assignments across clones.
- Record verification and remaining work in the issue.
  Close it with `br close <id> --reason "..."` only after its acceptance criteria pass.
- Before staging issue changes, run `br sync --flush-only`.
  Review `.beads/issues.jsonl` and share changes through the normal authorized Git workflow.
- If Git or BR reports a conflict, preserve both versions and resolve it deliberately.
  Ask before selecting a destructive force policy.

## Trailmix

Before any task, use the trailmix skill to check shared memory for relevant decisions, preferences, and procedures.

Agent docs are embedded in the binary: `guide/operating-guide.md` (`tmix instructions`), `guide/skill.md` (`tmix skill show`), and `guide/stub.md` (installed `SKILL.md`). `make docs` copies the stub to `skills/trailmix/SKILL.md`.
