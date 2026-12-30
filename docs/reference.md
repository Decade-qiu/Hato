# Hato Reference

Deep-dive reference for review scopes, model discovery, output schemas, exit codes, snapshot isolation, and development.

## Review Scope & Input

| Scope / Input | Behavior |
| --- | --- |
| **Working copy** (default) | `review-code` covers staged, unstaged, and non-ignored untracked files. An empty diff keeps the same scope (it does not fall back to `HEAD`). Use `--commit HEAD` to review the latest commit. |
| **Branch (`--base REF`)** | Compares the merge base with `HEAD`. Excludes current uncommitted source edits and includes local ignored artifacts. Tracked files at the selected revision take priority. Resolves refs locally without fetching. |
| **Commit (`--commit REF`)** | Checks the changes introduced by `REF` at its revision. Mutually exclusive with `--base`. |
| **Plans (`--plan FILE`)** | Resolves `FILE` relative to the caller. Inside a Git repository (or with `--repo DIR`), reviewers also receive a code snapshot. Outside Git without `--repo`, reviewers receive an empty repository. For a short standalone plan, supply it via `--prompt` and omit `--plan`. |
| **Repository (`--repo DIR`)** | Selects the repository containing `DIR`. Otherwise Hato uses the current repository for new reviews and the saved checkout for verification. |
| **Stdin (`-`)** | Use `--prompt -` or `--plan -` to read from stdin (only one input may use stdin). Files and stdin must be nonempty UTF-8 text up to 4 MiB. |

```sh
hato review-plan agy claude --plan - --json --prompt 'Check the rollback window.' <<'PLAN'
Write both fields for one week. Move reads to the new field, then remove the old one.
PLAN
```

## Model Discovery

`hato model list [AGENT...]` queries installed CLIs in parallel without needing a repository or sending a user prompt. By default it queries all three CLIs independently of the configured `agents` list, with a default timeout of `20s` per CLI (override via `--timeout`).

| CLI | Discovery Source |
| --- | --- |
| [Codex](https://developers.openai.com/codex/cli/reference/) | `codex debug models` supplies visible model slugs and reasoning levels (`default_effort` included in JSON when available). |
| [Antigravity](https://antigravity.google/docs/cli/reference/) | `agy models` lists native variants; Hato groups matching ID/display-name suffixes into [base models with effort levels](https://antigravity.google/docs/business/models/) while preserving exact native IDs in `variants`. |
| [Claude Code](https://code.claude.com/docs/en/cli-reference) | Streaming SDK initialization supplies model values (including aliases) and supported effort levels, with tools, MCP servers, and session persistence disabled. |

With `--json`, inspect `results[].agent`, `ok`, `models[].id`, and `models[].efforts`. A dash (`-`) in table view or an empty `efforts` array means the CLI advertised no separate effort levels—omit effort or clear an inherited level with `--effort -`. Catalogs depend on CLI version, account, and provider configuration; discovery does not test paid inference or guarantee quota. Reviews pass native IDs directly without a discovery round trip, so custom model IDs work as well.

## Progress, Output & Exit Codes

During `review-code`, `review-plan`, and `verify`, Hato writes progress to **stderr** at workspace preparation, launch, each CLI completion, and every 30 seconds while waiting. Findings, verdicts, and error details stay private until all reviewers finish.

```text
hato [review-code] preparing workspaces for codex, agy
hato [review-code] 0/2 done | running codex, agy | 0s elapsed
hato [review-code] 1/2 done | finished codex | running agy | 18s elapsed
hato [review-code] 1/2 done | running agy | 30s elapsed
hato [review-code] 2/2 done | finished agy | 42s elapsed
```

Final reports are written to **stdout** in request order. With `--json`, capture stdout separately and inspect top-level `error` and every `results[]` entry even on a nonzero exit. By default (`--json=false`), Hato writes Markdown reviews to stdout and session IDs, warnings, and errors to stderr.

Hato rewrites paths inside disposable checkouts to repository-relative paths in review text, warnings, and errors (e.g., `[main.go](file:///…/work/agy/main.go#L104-L116)` → `[main.go](main.go#L104-L116)`).

### JSON Verification Example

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

- `ok`: Reviewer returned a nonempty response. Always inspect `review`, `warning`, and `error`.
- `verdict` (on `verify`):
  - `verified`: All prior findings addressed with no new blockers.
  - `unresolved`: Remaining issues or regressions detected.
  - `inconclusive`: Insufficient evidence, missing/conflicting final verdict marker, missing explanation, or a positive verdict accompanied by a detected tool denial.

### Exit Codes

| Exit | Meaning |
| --- | --- |
| `0` | All requested reviews or catalogs returned, all selected verifications passed, or cleanup succeeded |
| `1` | A CLI, session, discovery, or workspace operation failed |
| `2` | Invalid arguments, configuration, or input |
| `3` | All verification calls returned `ok`, but at least one verdict was `unresolved` or `inconclusive` |
| `130` | Interrupted or terminated |

Deadlines begin when each CLI launches (allow extra time for snapshot prep/cleanup). A timeout terminates that process group while letting other reviewers finish. Each CLI's stdout is capped at 32 MiB.

## Verification Internals

Hato rebuilds each reviewer's private copy at its original absolute path and resumes native sessions:
- [Codex](https://developers.openai.com/codex/noninteractive/): `exec resume`
- [Antigravity](https://antigravity.google/docs/cli/headless/): `--conversation`
- Claude Code: `--resume`

Use the original account and CLI history directories. A lock prevents simultaneous verification and cleanup of the same review. Code verification always compares the **first reviewed snapshot** with the **current checkout** (including later commits, staged edits, and non-ignored new files). For `--base` and `--commit`, the starting point is the reviewed revision. Inspect dirty submodules separately because the parent tree records only their commit pointers.

## Storage & Snapshot Isolation

- **Private state**: Stored with `0600` permissions under `$XDG_STATE_HOME/hato` or `~/.local/state/hato` (override via absolute `HATO_STATE_DIR` outside the repo). `review.json` stores the checkout path, CLI/session mappings, requested model settings, review type, Git tree IDs, and per-run prompts/results (`runs`). Additional Git objects may contain uncommitted source, including sensitive files.
- **Retention**: Records expire after **7 idle days** and are pruned on later access. `hato forget ID` removes sessions for a review and releases the shared baseline on the last ID. `--no-save` skips writing Hato state completely (native CLI histories remain managed by each CLI).
- **Copy-on-write snapshots**: Hato freezes one snapshot before starting any reviewers, using `cp -c` on macOS and GNU `cp --reflink=auto` on Linux. Ignored dependencies, build outputs, and local config travel with the snapshot. `--reuse DIR` asserts that a repo-relative ignored directory exists.
- **Git & environment isolation**: Snapshot setup disables Git hooks (Git clean filters may still run when recording file contents). Linked worktrees, initialized submodules, and shared clones are detached from source Git metadata. Internal absolute symlinks and project-local cache paths are redirected where possible; external symlinks remain intact. `HATO_REVIEW=1` prevents recursive reviews.
- **Cleanup**: Disposable copies are removed on normal completion, failure, timeout, or interruption (a hard kill may leave a copy behind; verification clears stale copies before rebuilding). Avoid branch switches or large edits during snapshot creation.

## Development

```sh
make test
```

Tests run against temporary Git repositories and local CLI stand-ins—no sign-in or model quota required.

### Codebase Map

| Package | Responsibility |
| --- | --- |
| [`cmd/hato`](../cmd/hato/main.go) | CLI entrypoint |
| [`internal/cli`](../internal/cli/cli.go) | Subcommands, flag parsing, and help text |
| [`internal/config`](../internal/config/config.go) | Global/explicit config loading and model/effort resolution |
| [`internal/agent`](../internal/agent/agent.go) | CLI execution, event parsing, verdicts, and model discovery |
| [`internal/review`](../internal/review/review.go) | Parallel review orchestration and prompt layout |
| [`internal/session`](../internal/session/session.go) | Verification state, baselines, and locks |
| [`internal/workspace`](../internal/workspace/git.go) | CoW snapshots and environment isolation |

### Design References

- [T3 Code](https://github.com/pingdotgg/t3code/blob/9a3ba77954b78cf9a23c2eae511cef5a32ac7c0f/apps/server/src/vcs/worktreeCheckoutCache.ts)
- [Orca](https://github.com/stablyai/orca/blob/038684d3853e9916549084f05beb46c046714728/src/main/filesystem/macos-tree-clone.ts)
- [Worktrunk](https://github.com/max-sixty/worktrunk/blob/e705c7fc44513ee96e4c9e1a75ed7dbeabebd03a/src/commands/step/copy_ignored.rs)
- [codex-review](https://github.com/cloudsignal/codex-review)
- [OpenCode](https://github.com/anomalyco/opencode/blob/dev/packages/core/src/snapshot.ts)
