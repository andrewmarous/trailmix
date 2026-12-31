# Changelog

## Trailmix v0.3.1

- Fix SQLite crashes (`wasm error: out of bounds memory access`) during indexing and learning on some Intel amd64 CPUs. Update wazero to v1.9.0, which supports the Go 1.24 `memmove` change.
- Remove the sqlite-vec dependency. Hybrid search computes cosine distance in Go. Existing indexes keep working.

## Unreleased

- Accept navigation rebuilds that change more than 20 map pages, up to the documented limit of 60.
- Limit navigation to 100 links across all area maps, chosen for knowledge an agent would not think to search for. Existing vaults need one `tmix learning navigation build`; until then, scheduled map updates pause and jobs report the command. Rebuilds now delete map pages that are no longer linked.
- Retry a failed learning batch at most five times, waiting up to 12 hours between tries, then set it aside. Add `tmix learning sessions retry SESSION`.
- Send only maps and changed notes in routine navigation updates, instead of every linked note.
- Omit tool calls and results from long autonomous runs in learning and consolidation input. Conversation is kept, and review progress is unaffected.
- Report why a learning model call failed, such as a usage limit, and save the harness error output in a private `last_harness_error.log`.
- Name the invalid evidence entry in consolidation feedback.
- Restore a missing harness prefix in consolidation evidence when the note cites exactly one matching session and turn.
- Send learning reviews only the notes that local search finds relevant, instead of the whole vault. Learning uses hybrid search when `llama-server` and the embedding model are installed, and falls back to BM25.
- Default `retrieval.model` to `~/models/Qwen3-Embedding-0.6B-Q8_0.gguf`. Search stays in text mode by default.
- Add shared TOML settings for the vault, learning worker, sources, sync remote, and named remotes.
- Add bounded Pi and Codex learning adapters, queued proposals, and opt-in automatic publication.
- Add hourly learning-job installation through macOS launchd and Linux systemd user timers.
- Add readiness checks, worker status, publication conflict checks, and interrupted-job recovery.
- Retain legacy remote configuration until an explicit remote edit migrates it into TOML.
- Ship the agent skill as a stub that loads workflows from `tmix skill show`. Install it with `tmix skill setup`; check it with `tmix skill status`.
- Remove the operating guide from `AGENTS.md`. `tmix instructions` is now a command reference; workflows moved to the skill.

## Trailmix v0.1.0

First public release.

- Store shared agent memory as Markdown files.
- Search notes and resolve Obsidian wiki links and backlinks.
- Read, write, and append notes from the command line.
- Print the agent operating guide with `tmix instructions`.
- Back up notes to Git and synchronize through a configured remote.
- Schedule sync with macOS launchd or Linux systemd user timers.
- Optionally install Obsidian on supported systems.
- Install prebuilt binaries for macOS and Linux on AMD64 and ARM64.

## Limits

Windows and network filesystems are not supported in this release.
Notes are not encrypted. Use private repositories for backups.
External editors do not use Trailmix locks. Avoid external edits during sync.
Search, link scans, and backups do not provide consistent snapshots across notes.
Homebrew installs the CLI and skill files. Agent skill discovery requires manual setup.
