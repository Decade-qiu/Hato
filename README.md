# Hato

Ask Codex, Antigravity and Claude Code to review the same code or plan in parallel. Fix the findings in the original checkout, then send the latest files back to the same conversations with `hato verify`.

> **Use trusted repositories only.** Reviews copy ignored files, including `.env`, local Git configuration, hooks and build artifacts. Hato disables the reviewers' CLI sandboxes and approval prompts. Reviewers can run commands, access the host and send data to their providers. Each CLI uses its own credentials and quota.

## Quick start

Build with Go 1.25+ and Make. Hato runs on macOS and Linux with GNU cp. It needs Git 2.31+, `/bin/cp` and the CLIs you choose. Sign in to each CLI and make sure it is on PATH.

```sh
make build
./bin/hato -h
./bin/hato review-code codex claude --repo /path/to/repo --json \
  --prompt 'Can a retry charge twice? Cite the exact sequence and lines.'
```

To use Hato from other projects, run `make install` for `~/.local/bin/hato` and optionally `make install-skill` for [the agent skill](skills/hato-skill/SKILL.md) under `~/.agents/skills`. Override `PREFIX` or `SKILLS_DIR` to install elsewhere.

### Common commands

```sh
hato review-code codex claude --json --prompt 'Check cancellation races.'
hato review-code agy --base origin/main --json
hato review-code claude --commit HEAD --json
hato review-plan agy codex --plan docs/migration.md --json

# After applying fixes in the original checkout
hato verify "$SESSION_ID" --json
hato verify "$ID1" "$ID2" --json --prompt 'Recheck the retry path.'
hato verify "$PLAN_ID" --plan docs/migration.md --json

# Discover models and the effort levels each one advertises
hato model list
hato model list codex claude --json
```

Use `hato COMMAND -h` for command-specific options. Agent names can precede or follow the review command. Spaces and commas both work. Hato accepts the aliases `codex-cli`, `agy-cli` and `claude-code`. Select each CLI at most once per review.

## Set global defaults

The optional global file is `~/.config/hato/config.json`, or `$XDG_CONFIG_HOME/hato/config.json` when XDG_CONFIG_HOME is an absolute path. To try the [example config](config.example.json) without installing it, run `hato review-code --config ./config.example.json --prompt 'Check retries.'` from this project.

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

These model IDs are examples. Check `hato model list` for your installation before pinning one. All fields are optional. With the defaults above, the first command below runs both configured reviewers with JSON output. The second runs only Antigravity.

```sh
hato review-code --prompt 'Check cancellation races.'
hato review-code agy --prompt 'Check cancellation races.'
```

| Field | Effect |
| --- | --- |
| `agents` | Ordered defaults for new code and plan reviews. Explicit reviewers replace this list. Without defaults, name at least one CLI. |
| `json` | Emit a single JSON object. Use `--json=false` to get human-readable output for one call. |
| `timeout` | Deadline per CLI for reviews and verification. Defaults to `20m`. A command-line `--timeout` overrides this setting. |
| `no_save` | Skip saving new verification state. Use `--no-save=false` to enable it for a single review. |
| `instructions` | Shared review and verification guidance. Placed under `General Guidelines` after the built-in read-only rules and after the task-specific `Review Focus`. |
| `providers` | Optional `model` and `effort` defaults keyed by `codex`, `agy` or `claude`. Configuring a provider does not select it. |

Hato reads one file. `--config FILE` takes precedence over `HATO_CONFIG`, then the global location. A missing default file is fine. Missing explicitly selected files, unknown keys and invalid configuration fail before launching a reviewer. Hato never searches the current repository for configuration.

## Choose models and effort

```sh
# Pass a native ID and an effort level to one reviewer
hato review-code codex --model gpt-5.5 --effort high --json

# Use provider-specific IDs and override the shared effort for Claude
hato review-code codex claude --json \
  --model codex=gpt-5.5 --model 'claude=opus[1m]' \
  --effort high --effort claude=medium

# Override one reviewer for this verification
hato verify "$ID1" "$ID2" --effort codex=high --json
```

`--model ID` requires one reviewer. For multiple reviewers, repeat `--model AGENT=ID`. `--effort LEVEL` applies to all selected reviewers. A scoped flag wins over a shared flag regardless of order.

Model and effort inherit independently. Changing the model alone keeps the configured or saved effort. Use `--effort -` to omit the effort argument for this call, or `--effort claude=-` to clear it for one reviewer. This also works on `verify` and leaves saved defaults unchanged.

Verification reuses the model and effort requested for the original review, even after the config changes. Explicit overrides on `verify` apply to that call in Hato. A native client may also remember settings in its session. The JSON fields `model` and `effort` describe the values Hato passed. A provider may resolve an alias, apply a policy cap or select a fallback.

### How discovery works

`hato model list [AGENT...]` queries installed CLIs in parallel. It needs no repository and sends no user prompt. By default it queries all three, independently of the configured review list. Use `--timeout` to change the discovery deadline of 20 seconds per CLI.

| CLI | Source of model IDs and effort levels |
| --- | --- |
| [Codex](https://developers.openai.com/codex/cli/reference/) | `codex debug models` supplies visible model slugs and reasoning levels. JSON includes `default_effort` when available. |
| [Antigravity](https://antigravity.google/docs/cli/reference/) | `agy models` lists native variants. Hato groups matching ID and display-name suffixes into [base models with effort levels](https://antigravity.google/docs/business/models/). The `variants` map preserves the exact native IDs. |
| [Claude Code](https://code.claude.com/docs/en/cli-reference) | The streaming SDK initialization response supplies model values, including aliases, and each value's supported effort levels. Discovery disables tools, MCP servers and session persistence. |

With `--json`, read `results[].agent`, `ok`, `models[].id` and `models[].efforts`. A dash in the table or an empty effort list means the CLI advertised no separate levels. For that model, omit effort or clear an inherited level with `--effort -`. Catalogs depend on the CLI version, account and provider configuration. Discovery does not test paid inference or guarantee quota. If a CLI fails, Hato returns the other catalogs and an error for that CLI. Reviews pass native choices through without a discovery round trip, so custom model IDs also work.

## Review scope and input

- **Working copy** — `review-code` covers staged, unstaged and non-ignored untracked files. An empty diff keeps the same scope. Use `--commit HEAD` to review the latest commit.
- **Branch or commit** — `--base REF` compares the merge base with HEAD. `--commit REF` checks the changes introduced by that commit at its revision. Both exclude current uncommitted source edits and include local ignored artifacts. Tracked files at the selected revision take priority. Hato resolves refs locally without fetching.
- **Plans** — `review-plan --plan FILE` resolves the file relative to the caller. Inside a Git repository, reviewers also get a code snapshot. Outside Git, omitting `--repo` gives each reviewer an empty repository. For a short standalone plan, supply it as `--prompt` and omit `--plan`.
- **Location** — `--repo DIR` selects the repository containing that directory. Otherwise Hato uses the current repository for a new review and the saved checkout for verification.
- **Input** — Use `--prompt -` or `--plan -` for stdin. Only one input may use stdin. Files and stdin must contain nonempty UTF-8 text up to 4 MiB.

```sh
hato review-plan agy claude --plan - --json --prompt 'Check the rollback window.' <<'PLAN'
Write both fields for one week. Move reads to the new field, then remove the old one.
PLAN
```

## Verify fixes

1. Keep the native `session_id` for each result with `can_verify: true`. Check the findings against the original source.
2. Make fixes in the original checkout and run relevant tests. A commit is optional.
3. Pass one or more IDs from the same review to `hato verify`. The repeatable `--session-id ID` flag also works. For plans, provide the full revised plan with `--plan FILE` or `--plan -`.
4. Inspect the evidence and address remaining issues. Reuse the same IDs for each subsequent round. Use `hato forget ID` when the record is no longer needed.

Hato rebuilds each reviewer's private copy at its original absolute path. It resumes [Codex](https://developers.openai.com/codex/noninteractive/) with `exec resume`, Antigravity with [`--conversation`](https://antigravity.google/docs/cli/headless/) and Claude Code with `--resume`. Use the original account and CLI history directories. Missing or mismatched session IDs cause an error. A lock prevents simultaneous verification and cleanup of the same review.

Code verification always compares the **first reviewed snapshot** with the **current checkout**, including later commits and uncommitted changes. Check the current branch before verifying. Hato tracks the index and files on disk separately using a temporary index in the isolated copy. Reviewers receive runnable Git diff commands that include non-ignored new files. For `--base` and `--commit`, the starting point is the reviewed revision. Supply only the session IDs on verification. Inspect dirty submodules separately because the parent tree records only their commit pointers.

## Results and exit codes

During `review-code`, `review-plan` and `verify`, Hato writes progress to **stderr** at workspace preparation, launch, each CLI completion and every 30 seconds while waiting. A completion line only indicates that a CLI stopped. Findings, verdicts and error details stay private until all reviewers finish.

```text
hato [review-code] preparing workspaces for codex, agy
hato [review-code] 0/2 done | running codex, agy | 0s elapsed
hato [review-code] 1/2 done | finished codex | running agy | 18s elapsed
hato [review-code] 1/2 done | running agy | 30s elapsed
hato [review-code] 2/2 done | finished agy | 42s elapsed
```

Read the final report from **stdout** in request order. With `--json`, capture stdout separately and check the top-level `error` and each result even on a nonzero exit. By default, Hato writes Markdown reviews to stdout and session IDs, warnings and errors to stderr.

Hato converts paths inside a reviewer's disposable checkout to repository-relative paths in review text, warnings and errors. For example, `[main.go](file:///…/work/agy/main.go#L104-L116)` becomes `[main.go](main.go#L104-L116)`. Resolve citations against the reviewed revision.

```json
{
  "command": "verify",
  "results": [
    {
      "agent": "codex",
      "session_id": "01234567-89ab-cdef-0123-456789abcdef",
      "can_verify": true,
      "ok": true,
      "verdict": "unresolved",
      "review": "Cancellation is fixed. The retry path at src/job.go:57 still enqueues work. TestCancelRetry failed.",
      "duration_ms": 5300
    }
  ]
}
```

`ok` means the reviewer returned a nonempty response. Check `review`, `warning` and `error` for evidence and blocked actions. On verification, `verified` means the reviewer considers all findings addressed with no new blockers. `unresolved` indicates remaining problems. `inconclusive` indicates insufficient evidence. Hato also returns `inconclusive` for a missing or conflicting final verdict marker, a missing explanation, or a positive verdict with a detected tool denial.

| Exit | Meaning |
| --- | --- |
| 0 | All requested reviews or catalogs returned, all selected verifications passed, or cleanup succeeded |
| 1 | A CLI, session, discovery or workspace operation failed |
| 2 | Invalid arguments, configuration or input |
| 3 | All verification calls returned but at least one verdict was unresolved or inconclusive |
| 130 | Interrupted or terminated |

Deadlines start when each CLI launches. Allow extra time for snapshot preparation and cleanup. A timeout stops that process group and lets other reviewers finish. Each CLI's stdout is limited to 32 MiB, including event streams.

## Storage and isolation

- Hato stores private verification records (`0600`) under `$XDG_STATE_HOME/hato` or `~/.local/state/hato`. Set `HATO_STATE_DIR` to an absolute directory outside the repository to relocate them. `review.json` includes the checkout path, CLI and session associations, requested model settings, review type, Git tree IDs, and per-run prompts and reviewer results (`runs`) for local inspection. Additional Git objects can contain uncommitted source, including sensitive files. Before the first commit, this can include all non-ignored source.
- Records expire after seven idle days and are pruned on later access. Removing the last session with `forget` releases the shared baseline and `review.json`. `--no-save` skips writing Hato state completely. Native CLIs still manage their own history separately. If the baseline cannot be saved, check `can_verify` and `warning`. Sessions without a baseline require a new review.
- Hato freezes one snapshot before starting any reviewers. Each copy has private Git metadata and a temporary directory. On macOS Hato uses `cp -c` and on Linux GNU `cp --reflink=auto`. Large repositories can require a full copy. Ignored dependencies, build outputs and local configuration travel with the snapshot. `--reuse DIR` checks for an ignored directory relative to the repository root. External caches, databases, services and ports may still be shared.
- Snapshot setup disables Git hooks. Git clean filters can run when recording file contents. Reviewers inherit copied configuration and hooks. Linked worktrees, initialized submodules and shared clones are detached from source Git metadata. Historical checkouts use available local submodule commits and Git LFS objects. Missing objects or mismatched dependencies can prevent checks.
- Internal absolute symlinks and project-local cache paths are redirected where possible. External symlinks stay intact. Scripts and hard-coded paths may reach outside the copy. Review prompts allow tests and prohibit edits or commits, but the CLIs retain host access. Hato never merges changes back. `HATO_REVIEW=1` prevents recursive reviews.
- Avoid branch switches or large edits during snapshot creation. Hato removes disposable copies after normal completion, failure, timeout or interruption. A hard kill may leave a copy behind. Verification clears any stale copy before rebuilding.

## Development

```sh
make test
```

Tests use temporary Git repositories and local CLI stand-ins. They need no sign-in or model quota. See [cmd/hato](cmd/hato/main.go) and [internal/cli](internal/cli/cli.go) for the CLI, [internal/config](internal/config/config.go) for settings, [internal/agent](internal/agent/agent.go) for client execution, event parsing and model discovery, [internal/review](internal/review/review.go) for parallel review orchestration, [internal/session](internal/session/session.go) for verification state and baselines, and [internal/workspace](internal/workspace/git.go) for snapshots and environment isolation.

Design references include [T3 Code](https://github.com/pingdotgg/t3code/blob/9a3ba77954b78cf9a23c2eae511cef5a32ac7c0f/apps/server/src/vcs/worktreeCheckoutCache.ts), [Orca](https://github.com/stablyai/orca/blob/038684d3853e9916549084f05beb46c046714728/src/main/filesystem/macos-tree-clone.ts), [Worktrunk](https://github.com/max-sixty/worktrunk/blob/e705c7fc44513ee96e4c9e1a75ed7dbeabebd03a/src/commands/step/copy_ignored.rs), [codex-review](https://github.com/cloudsignal/codex-review) and [OpenCode](https://github.com/anomalyco/opencode/blob/dev/packages/core/src/snapshot.ts).
