<div align="center">

<img src="assets/banner.svg" alt="Hato" width="320" />

# Hato

**Send once. Hear every voice. Verify the return.**

[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux-000000?logo=apple&logoColor=white)](#quick-start)
[![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Git](https://img.shields.io/badge/Git-2.31%2B-F05032?logo=git&logoColor=white)](https://git-scm.com/)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

[What is Hato?](#what-is-hato) · [Features](#features--highlights) · [Quick Start](#quick-start) · [Commands](#common-commands) · [Configuration](#configuration) · [Verification](#verification-workflow) · [Full Reference](docs/reference.md)

</div>

---

## What is Hato?

**Hato** is an **agent-oriented CLI** for parallel multi-model code and plan reviews. Built to be invoked autonomously by coding agents via its bundled [Agent Skill](skills/hato-skill/SKILL.md) (and just as ergonomic for developers in the terminal), it solves the "single agent grading its own work" problem: dispatch the same working diff, branch, commit, or design plan once to independent reviewer CLIs (`codex`, `agy`, and `claude`) inside isolated copy-on-write snapshots, collect structured JSON findings together, and resume the exact same reviewer conversations with `hato verify` to confirm fixes before shipping.

<p align="center">
  <img src="assets/preview.svg" alt="Hato CLI Preview" width="100%" />
</p>

> [!IMPORTANT]
> **Use trusted repositories only.** Hato copies ignored files (including `.env`, local Git config, hooks, and build artifacts) into disposable snapshots and disables reviewer CLI sandboxes and approval prompts. Reviewers can run commands, access the host, and send data to their providers using each CLI's own credentials and quota.

## Features & Highlights

- **Parallel Multi-Agent Reviews** — Dispatch the same code diff, commit, branch, or design plan to `codex`, `agy` (Antigravity), and `claude` (Claude Code) simultaneously, keeping each reviewer independent until every run completes.
- **Fast Copy-on-Write Snapshots** — Freezes a lightweight, isolated copy-on-write snapshot per run so reviewers can inspect files and run tests freely without ever modifying your working tree.
- **Stateful Fix Verification (`hato verify`)** — Apply fixes locally, then send the latest changes back to the exact same reviewer conversations to receive structured `verified`, `unresolved`, or `inconclusive` verdicts.

## Quick Start

**Prerequisites:** Go 1.25+, Make, Git 2.31+, `/bin/cp` (macOS or Linux with GNU `cp`), and at least one signed-in reviewer CLI (`codex`, `agy`, or `claude`) on `PATH`.

```sh
# Build locally
make build
./bin/hato -h

# Install binary to ~/.local/bin/hato (override with PREFIX=...)
make install

# Optional: install the Hato agent skill to ~/.agents/skills (override with SKILLS_DIR=...)
make install-skill
```

Run your first parallel review:

```sh
hato review-code codex claude --repo /path/to/repo --json \
  --prompt 'Can a retry charge twice? Cite the exact sequence and lines.'
```

## Common Commands

Agent names can precede or follow the review subcommand (spaces or commas both work). Aliases `codex-cli`, `agy-cli`, and `claude-code` are also accepted. Run `hato COMMAND -h` for full options.

### Code & Plan Reviews

```sh
# Review current working copy (staged, unstaged, and non-ignored untracked files)
hato review-code codex claude --json --prompt 'Check cancellation races.'

# Review a branch against a base ref, or a single commit
hato review-code agy --base origin/main --json
hato review-code claude --commit HEAD --json

# Review a design or migration plan (from a file or stdin via --plan -)
hato review-plan agy codex --plan docs/migration.md --json
```

### Fix Verification & Cleanup

```sh
# Verify fixes in the original checkout using session IDs from the initial review
hato verify "$SESSION_ID" --json
hato verify "$ID1" "$ID2" --json --prompt 'Recheck the retry path.'

# Verify a revised plan
hato verify "$PLAN_ID" --plan docs/migration.md --json

# Remove local Hato verification state (preserves native CLI history)
hato forget "$ID1" "$ID2"
```

### Model Discovery

```sh
# List available models and advertised effort levels across installed CLIs
hato model list
hato model list codex claude --json
```

### Key Flags

| Flag | Applies To | Description |
| --- | --- | --- |
| `--prompt TEXT\|-` | `review-*`, `verify` | Review focus or stdin (`-`). Without `--plan`, supplies the plan text in `review-plan`. |
| `--base REF` / `--commit REF` | `review-code` | Mutually exclusive. Review merge-base..HEAD or a single commit (excludes uncommitted edits). |
| `--plan FILE\|-` | `review-plan`, `verify` | Path to plan file (relative to caller) or stdin (`-`). |
| `--model [AGENT=]ID` | `review-*`, `verify` | Pin model ID. Repeat `AGENT=ID` when running multiple reviewers. |
| `--effort [AGENT=]LEVEL` | `review-*`, `verify` | Set reasoning effort, or pass `-` / `AGENT=-` to clear an inherited level. |
| `--repo DIR` | `review-*`, `verify` | Target repository directory (defaults to current repo, or saved checkout on `verify`). |
| `--reuse DIR` | `review-*`, `verify` | Assert that a repo-relative Git-ignored directory exists in the snapshot. |
| `--timeout DURATION` | `review-*`, `verify`, `model list` | Per-CLI deadline (`20m` default for reviews/verify, `20s` for `model list`). |
| `--json` | All commands | Emit a single JSON report to `stdout`. |
| `--no-save` | `review-*` | Skip saving local verification state. |
| `--config FILE` | All commands | Override config file path. |

## Configuration

Hato reads **one** optional JSON configuration file with the following precedence:

1. `--config FILE` (CLI flag)
2. `HATO_CONFIG` (environment variable)
3. `$XDG_CONFIG_HOME/hato/config.json` (if absolute) or `~/.config/hato/config.json`

A missing default file is ignored. Explicitly selected missing files, unknown keys, or invalid values fail fast before launching any reviewer. Hato never reads configuration from the target repository.

Try the bundled [config.example.json](config.example.json) without installing it:

```sh
hato review-code --config ./config.example.json --prompt 'Check retries.'
```

### Example `config.json`

```json
{
  "agents": ["codex", "claude"],
  "json": true,
  "timeout": "20m",
  "no_save": false,
  "instructions": "Cite repository-relative paths and line numbers. Report checks you actually ran.",
  "providers": {
    "codex": { "model": "gpt-5.5", "effort": "high" },
    "claude": { "model": "opus[1m]", "effort": "medium" },
    "agy": { "model": "gemini-4-neon", "effort": "high" }
  }
}
```

> Model IDs above are examples—run `hato model list` to inspect the IDs and effort levels available in your environment.

### Configuration Fields

All fields are optional:

| Field | Type | Default | Effect |
| --- | --- | --- | --- |
| `agents` | `string[]` | `[]` | Ordered default reviewers for `review-code` and `review-plan`. Passing explicit reviewers on the CLI replaces this list. |
| `json` | `bool` | `false` | Emit a single JSON object to `stdout`. Override for one run with `--json=false`. |
| `timeout` | `string` | `"20m"` | Positive Go duration deadline per CLI (e.g. `"15m"`, `"30m"`). Overridden by `--timeout`. |
| `no_save` | `bool` | `false` | Skip saving local verification records and baselines. Override with `--no-save=false`. |
| `instructions` | `string` | `""` | Shared guidance appended under `General Guidelines` (after built-in read-only rules and task-specific `Review Focus`). |
| `providers` | `object` | `{}` | Per-provider `{ "model", "effort" }` defaults keyed by `codex`, `agy`, or `claude`. Configuring a provider does not select it. |

### Model & Effort Resolution

```sh
# Single reviewer with native ID and effort
hato review-code codex --model gpt-5.5 --effort high --json

# Multiple reviewers with scoped overrides (scoped flags always beat shared flags)
hato review-code codex claude --json \
  --model codex=gpt-5.5 --model 'claude=opus[1m]' \
  --effort high --effort claude=medium

# Clear an inherited effort level on verify without changing saved defaults
hato verify "$ID1" "$ID2" --effort claude=- --json
```

- **Independent inheritance**: Changing `--model` alone keeps the configured or saved `effort`.
- **Verification stability**: `hato verify` inherits the model and effort from the original review even if `config.json` changed later.
- **Pass-through IDs**: Reviews pass native model IDs directly without a discovery round trip, so custom model IDs and aliases work.

## Verification Workflow

1. Run `review-code` or `review-plan` and save each `session_id` where `can_verify: true`.
2. Apply fixes and run tests in your **original checkout** (committing is optional).
3. Run `hato verify ID [ID...]` (for plans, pass the full revised plan with `--plan FILE|-`). Hato diffs the original snapshot against your current checkout and resumes the exact reviewer sessions.
4. Inspect each result's `verdict` (`verified`, `unresolved`, or `inconclusive`) and iterate with the same IDs until clean. Run `hato forget ID` when done (records also expire automatically after 7 idle days).

| Exit Code | Meaning |
| --- | --- |
| `0` | All reviews/catalogs succeeded, all verifications passed (`verified`), or cleanup succeeded |
| `1` | CLI, session, discovery, or workspace failure |
| `2` | Invalid arguments, configuration, or input |
| `3` | All verify calls returned `ok`, with at least one `unresolved` or `inconclusive` verdict |
| `130` | Interrupted or terminated |

## More Documentation

- [**Full Reference (`docs/reference.md`)**](docs/reference.md) — Detailed review scopes, model discovery internals, JSON output schema, snapshot isolation & storage layout, and development guide.
- [**Agent Skill (`skills/hato-skill/SKILL.md`)**](skills/hato-skill/SKILL.md) — Instructions for coding agents invoking Hato autonomously.
- [**Example Config (`config.example.json`)**](config.example.json) — Ready-to-use configuration template.

## License

Licensed under the [Apache License 2.0](LICENSE).
