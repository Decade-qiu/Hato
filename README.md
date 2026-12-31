<div align="center">

<img src="assets/banner.svg" alt="Hato" width="320" />

**Send once. Hear every voice. Verify the return.**

[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux-000000?logo=apple&logoColor=white)](#quick-start)
[![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Git](https://img.shields.io/badge/Git-2.31%2B-F05032?logo=git&logoColor=white)](https://git-scm.com/)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

[What is Hato?](#what-is-hato) · [Features](#features--highlights) · [Quick Start](#quick-start) · [Commands](#common-commands) · [Configuration](#configuration) · [Verification](#verification-workflow) · [Full Reference](docs/reference.md)

</div>

---

## What is Hato?

**Hato** is an **agent-oriented CLI** for parallel code and plan reviews across multiple models. With the bundled [Agent Skill](skills/hato-skill/SKILL.md), a coding agent can get independent feedback on its own work, compare findings, and ask the same reviewers to check its fixes. You can run the entire workflow directly from the terminal.

<p align="center">
  <img src="assets/preview.svg" alt="Illustration of a parallel review and follow-up verification" width="100%" />
</p>

> [!IMPORTANT]
> **Use trusted repositories only.** Hato copies ignored files (including `.env`, local Git config, hooks, and build artifacts) into disposable snapshots and disables reviewer CLI sandboxes and approval prompts. Reviewers can run commands, access the host, and send data to their providers using each CLI's own credentials and quota.

## Features & Highlights

- **Parallel Multi-Agent Reviews** — Send the same uncommitted changes, branch, commit, or design plan to Codex (`codex`), Antigravity (`agy`), and Claude Code (`claude`) in one command. Each reviews independently. Compare their findings in a single Markdown or JSON report.
- **Fast Copy-on-Write Snapshots** — Hato captures the project once and gives each reviewer a separate workspace to inspect code and run tests. On supported filesystems, the copies share unchanged data, including local dependencies and build artifacts.
- **Stateful Fix Verification (`hato verify`)** — Resume the original conversations so reviewers can check their earlier findings against your code changes or revised plan. Code comparisons start from the first reviewed snapshot. Configurable round limits keep automated verification from looping indefinitely.

## Quick Start

To build from source, install Go 1.25+ and Make. Reviews require Git 2.31+, `/bin/cp` (macOS or Linux with GNU `cp`) and at least one signed-in reviewer CLI (`codex`, `agy` or `claude`) on `PATH`.

```sh
# Build locally
make build
./bin/hato -h

# Inspect the example configuration without launching reviewers
./bin/hato instructions --config ./config.example.json --json
./bin/hato verify-limits --config ./config.example.json --json

# Install binary to ~/.local/bin/hato (override with PREFIX=...)
make install

# Optional: install the Hato agent skill to ~/.agents/skills (override with SKILLS_DIR=...)
make install-skill
```

The examples below use `hato` on `PATH`. Use `./bin/hato` for a local build. This command sends uncommitted changes to two reviewers.

```sh
hato review-code codex claude --repo /path/to/repo --json \
  --prompt 'Can a retry charge twice? Cite the exact sequence and lines.'
```

## Common Commands

Agent names can precede or follow the review subcommand (spaces or commas both work). Aliases `codex-cli`, `agy-cli`, and `claude-code` are also accepted. Run `hato COMMAND -h` for full options.

### Inspect Review Guidelines

```sh
hato instructions --json
```

This shows both `review` and `verify` instructions without starting a reviewer. Use the same `--config FILE` as the intended run. Add only missing context or constraints to `--prompt`.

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
hato verify "$ID1" "$ID2" --json

# Verify a revised plan
hato verify "$PLAN_ID" --plan docs/migration.md --json

# Inspect current thresholds or a saved session's remaining rounds
hato verify-limits --json
hato verify-limits "$SESSION_ID" --json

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
| `--prompt TEXT\|-` | `review-*`, `verify` | Brief focus or constraints, or stdin (`-`). Usually omitted on `verify`. Without `--plan`, supplies the plan text in `review-plan`. |
| `--base REF` / `--commit REF` | `review-code` | Mutually exclusive. Review merge-base..HEAD or a single commit (excludes uncommitted edits). |
| `--plan FILE\|-` | `review-plan`, `verify` | Plan file relative to the caller, or stdin (`-`). Required when verifying a plan. |
| `--session-id ID` | `verify`, `verify-limits`, `forget` | Alternative to a positional ID. Repeat for `verify` or `forget` within one review. |
| `--model [AGENT=]ID` | `review-*`, `verify` | Pin model ID. Repeat `AGENT=ID` when running multiple reviewers. |
| `--effort [AGENT=]LEVEL` | `review-*`, `verify` | Set reasoning effort, or pass `-` / `AGENT=-` to clear an inherited level. |
| `--repo DIR` | `review-*`, `verify` | Target repository directory (defaults to current repo, or saved checkout on `verify`). |
| `--reuse DIR` | `review-*`, `verify` | Check that a repo-relative Git-ignored directory exists in the source. Repeat for multiple directories. |
| `--timeout DURATION` | `review-*`, `verify`, `model list` | Per-CLI deadline (`20m` default for reviews/verify, `20s` for `model list`). |
| `--json` | All commands | Emit a single JSON report to `stdout`. |
| `--no-save` | `review-*` | Skip saving local verification state. |
| `--config FILE` | All commands | Override config file path. |

## Configuration

Hato reads **one** optional JSON configuration file with the following precedence:

1. `--config FILE` (CLI flag)
2. `HATO_CONFIG` (environment variable)
3. `$XDG_CONFIG_HOME/hato/config.json` (if absolute) or `~/.config/hato/config.json`

A missing default file is ignored. Explicitly selected missing files, unknown keys or invalid values fail before launching any reviewer. Hato does not search the target repository for configuration.

Pass the bundled [config.example.json](config.example.json) to use its reviewers and settings for a single run.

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
  "verify_limits": { "soft": 2, "hard": 3 },
  "instructions": {
    "review": "Review in context. Skip nits and speculative safeguards. For each material issue, give the location (file:line or plan step), realistic trigger, impact and minimal fix. Say if none qualify.",
    "verify": "Recheck only prior findings and direct regressions. Briefly note resolved or invalid findings. Cite evidence for open issues and flag any uncertainty."
  },
  "providers": {
    "codex": { "effort": "high" },
    "claude": { "effort": "medium" }
  }
}
```

> **Upgrading an existing config?** Replace a single `instructions` string with an object. Put shared text in both `review` and `verify` if it applies to both phases. Omit either field to leave that phase without guidelines.

### Configuration Fields

All fields are optional. If `agents` is empty, name at least one reviewer on the command line for new reviews.

| Field | Type | Default | Effect |
| --- | --- | --- | --- |
| `agents` | `string[]` | `[]` | Ordered default reviewers for `review-code` and `review-plan`. Passing explicit reviewers on the CLI replaces this list. |
| `json` | `bool` | `false` | Emit a single JSON object to `stdout`. Override for one run with `--json=false`. |
| `timeout` | `string` | `"20m"` | Per-reviewer deadline for review and verification. `model list` has its own `20s` default. Override either with `--timeout`. |
| `no_save` | `bool` | `false` | Skip saving local verification records and baselines. Override with `--no-save=false`. |
| `verify_limits` | `object` | `{"soft":2,"hard":3}` | Per-session round limits saved at review time. Use positive integers with `soft <= hard`. |
| `instructions` | `object` | `{}` | Optional `review` and `verify` strings. Each applies only to its own phase. |
| `providers` | `object` | `{}` | Per-provider `{ "model", "effort" }` defaults keyed by `codex`, `agy`, or `claude`. Configuring a provider does not select it. |

Hato sends **Review Focus** (optional `--prompt`), **Target Scope** (generated scope and any plan text) and **General Guidelines** (the current phase's configured instructions) in that order. Only **Target Scope** is built in. See [prompt layout](docs/reference.md#prompt-layout).

### Model & Effort Resolution

Run `hato model list` for the model IDs and effort levels offered by your installed CLIs. The following IDs are examples.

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

Hato passes native model IDs and aliases directly to each CLI. Changing `--model` alone keeps the configured effort. Verification inherits both settings from the original review. See [which settings apply on verification](docs/reference.md#which-settings-apply-on-verification) for the full list.

## Verification Workflow

1. Run `review-code` or `review-plan` and save each `session_id` where `can_verify: true`.
2. Check each finding against the actual code or plan. Weigh likelihood and impact before making changes. Apply and test worthwhile fixes in your **original checkout**.
3. Run `hato verify ID [ID...]` with IDs from **one review**. For code, Hato compares the first reviewed snapshot with your current checkout, including later commits. For plans, pass the full revision with `--plan FILE|-`. Add `--prompt` only for new evidence or questions.
4. Read each `review` and any `warning` or `error`. The caller decides whether the fixes address the findings. Exit 0 means all requested reviewers returned successfully, even if issues remain.

The `"soft"` reminder can span multiple rounds. Focus further checks on important fixes when useful. At `"hard"`, `can_verify` becomes `false`. Further calls containing an exhausted ID fail before launching reviewers. Use `hato verify-limits ID --json` for the saved thresholds and remaining rounds. See [round counting](docs/reference.md#verification-limits) for details.

Run `hato forget ID` when done. Removing the last ID releases the shared history and baseline. Records also expire after 7 idle days.

| Exit Code | Meaning |
| --- | --- |
| `0` | Command succeeded. Evaluate any review text separately. |
| `1` | CLI, session, discovery, or workspace failure |
| `2` | Invalid arguments, configuration, or input |
| `130` | Interrupted or terminated |

## More Documentation

- [**Full Reference (`docs/reference.md`)**](docs/reference.md) — Detailed review scopes, model discovery internals, JSON output schema, snapshot isolation & storage layout, and development guide.
- [**Agent Skill (`skills/hato-skill/SKILL.md`)**](skills/hato-skill/SKILL.md) — Instructions for coding agents invoking Hato autonomously.
- [**Example Config (`config.example.json`)**](config.example.json) — Ready-to-use configuration template.

## License

Licensed under the [Apache License 2.0](LICENSE).
