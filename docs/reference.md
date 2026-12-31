# Hato Reference

Use `hato -h` to list commands and `hato COMMAND -h` for accepted flags. Help works without a valid config or an installed reviewer. The [configuration guide](../README.md#configuration) covers file selection, defaults and model overrides.

## Review Scope & Input

| Scope / Input | Behavior |
| --- | --- |
| **Working copy** (default) | `review-code` covers staged, unstaged, and non-ignored untracked files. An empty diff keeps the same scope (it does not fall back to `HEAD`). Use `--commit HEAD` to review the latest commit. |
| **Branch (`--base REF`)** | Reviews the diff from the merge base of `REF` and `HEAD` through `HEAD`. The reviewer receives a checkout at `HEAD` and a runnable Git diff command with both commit IDs. |
| **Commit (`--commit REF`)** | Reviews the changes introduced by the resolved commit. The reviewer receives a checkout at that revision and the full commit ID. |
| **Plans (`--plan FILE`)** | Resolves `FILE` relative to the caller. Inside a Git repository (or with `--repo DIR`), reviewers also receive a code snapshot. Outside Git without `--repo`, reviewers receive an empty repository. For a short standalone plan, supply it via `--prompt` and omit `--plan`. |
| **Repository (`--repo DIR`)** | Selects the repository containing `DIR`. Otherwise Hato uses the current repository for new reviews and the saved checkout for verification. |
| **Ignored directory (`--reuse DIR`)** | Checks that the source contains a real Git-ignored directory at this repo-relative path. The flag is repeatable. Ignored files are already copied automatically. |
| **Stdin (`-`)** | Use `--prompt -` or `--plan -` to read from stdin (only one input may use stdin). Files and stdin must be nonempty UTF-8 text up to 4 MiB. |

The two revision flags are mutually exclusive and use local Git refs without fetching. Both exclude pending source edits and copy ignored artifacts where they do not conflict with tracked files at the selected revision. Mentioning a branch in `--prompt` leaves the selected Git scope unchanged.

### Inspect instructions

`hato instructions [--config FILE] [--json]` reads the same config as a review. It needs no Git checkout, session or reviewer CLI. With `--json` it returns both phase strings, using `""` for missing values. Running `hato instructions --config ./config.example.json --json` from the project root gives the following output.

```json
{
  "command": "instructions",
  "review": "Review in context. Skip nits and speculative safeguards. For each material issue, give the location (file:line or plan step), realistic trigger, impact and minimal fix. Say if none qualify.",
  "verify": "Recheck only prior findings and direct regressions. Briefly note resolved or invalid findings. Cite evidence for open issues and flag any uncertainty."
}
```

### Prompt layout

| Section, in order | Source |
| --- | --- |
| Review Focus | Optional `--prompt`. First-time reviewers cannot see the parent chat. Add context missing from the scope and guidelines. |
| Target Scope | Hato provides the review target, the verification comparison, or the full plan. This is the only built-in section. |
| General Guidelines | `instructions.review` for code and plan reviews, `instructions.verify` for verification. Missing or blank values omit the section. |

Hato reads the active instructions on each invocation. It adds no default editing restrictions or response format. Verification resumes the original conversation, so there is usually no need to repeat previous findings or summarize every fix.

To send the full plan on stdin and a separate review focus, use a quoted heredoc.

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

During `review-code`, `review-plan`, and `verify`, Hato writes progress to **stderr** at workspace preparation, launch, each CLI completion, and every 30 seconds while waiting. Findings and error details stay private until all reviewers finish.

```text
hato [review-code] preparing workspaces for codex, agy
hato [review-code] 0/2 done | running codex, agy | 0s elapsed
hato [review-code] 1/2 done | finished codex | running agy | 18s elapsed
hato [review-code] 1/2 done | running agy | 30s elapsed
hato [review-code] 2/2 done | finished agy | 42s elapsed
```

Final reports are written to **stdout** in request order. With `--json`, capture stdout separately and inspect top-level `error` and every available `results[]` entry even on a nonzero exit. An early failure can omit `results`. By default (`--json=false`), Hato writes Markdown reviews to stdout and session IDs, warnings and errors to stderr.

For each initial review, save the `session_id` only if `can_verify` is true. A CLI can supply an ID even when a run fails or `--no-save` is enabled. Check `warning` if Hato could return the review but could not save its baseline or session.

Hato rewrites paths inside disposable checkouts to repository-relative paths in review text, warnings and errors.

### JSON Review Example

```json
{
  "command": "review-code",
  "results": [
    {
      "agent": "codex",
      "session_id": "01234567-89ab-cdef-0123-456789abcdef",
      "can_verify": true,
      "ok": true,
      "review": "A canceled job can still enqueue a retry at src/job.go:57.",
      "duration_ms": 18400
    }
  ]
}
```

After making changes in the original checkout, pass the saved ID to `hato verify ID --json`. If you selected multiple reviewers, send eligible IDs from the same review together.

### JSON Verification Example

In this second round the reviewer still finds a race. The soft reminder leaves another round available.

```json
{
  "command": "verify",
  "results": [
    {
      "agent": "codex",
      "session_id": "01234567-89ab-cdef-0123-456789abcdef",
      "can_verify": true,
      "verify_round": 2,
      "verify_limit": "soft",
      "ok": true,
      "warning": "Soft verify limit reached (2/3). Consider focusing any further verification on critical fixes or remaining blockers.",
      "review": "TestCancelRetry still fails when cancellation occurs between the check and the enqueue at src/job.go:57.",
      "duration_ms": 5300
    }
  ]
}
```

- `ok` indicates that the reviewer returned a nonempty response in the expected session. Read `review`, `warning` and `error` to assess the evidence and any blocked checks.
- `verify_round` counts attempts for this session starting at 1. `verify_limit` appears when a threshold is reached. `can_verify` indicates whether another round is available.

The caller assesses each free-form review. A successful run may still report open issues. If upgrading an integration, read `review` and `warning` directly. Hato no longer emits a `verdict` field or uses exit code 3.

### Exit Codes

| Exit | Meaning |
| --- | --- |
| `0` | Command succeeded, including verification calls that report remaining issues |
| `1` | A CLI, session, discovery, or workspace operation failed |
| `2` | Invalid arguments, configuration, or input |
| `130` | Interrupted or terminated |

Deadlines begin when each CLI launches (allow extra time for snapshot prep/cleanup). A timeout terminates that process group while letting other reviewers finish. Each CLI's stdout is capped at 32 MiB.

## Verification Internals

Hato rebuilds each reviewer's private copy at its original absolute path and resumes native sessions:
- [Codex](https://developers.openai.com/codex/noninteractive/): `exec resume`
- [Antigravity](https://antigravity.google/docs/cli/headless/): `--conversation`
- Claude Code: `--resume`

Use the original account and CLI history directories. Pass session IDs from a single review to `verify` or `forget`, either as positional IDs or with repeated `--session-id ID`. A lock prevents simultaneous verification and cleanup of the same review.

- **Code** — Hato compares the **first reviewed snapshot** with the **current checkout**, including later commits, staged edits and non-ignored new files. For `--base` and `--commit`, the starting point is the reviewed revision. Inspect dirty submodules separately because the parent tree records only their commit pointers.
- **Plans** — Pass the complete revision with `--plan FILE` or `--plan -`. A plan originally reviewed outside Git keeps its empty repository. In that case `--repo` and `--reuse` are unavailable.

### Which settings apply on verification?

| Setting | Source |
| --- | --- |
| Reviewers, checkout and baseline | Original review, restricted to the requested session IDs |
| Model and effort | Original per-reviewer selections. Explicit flags override them for this call only. |
| Round limits | Saved when the review was created. Start a new review for records created without `verify_limits`. |
| Guidelines, timeout and output | Current `instructions.verify`, `timeout` and `json`. The flags `--timeout` and `--json` override config. |

### Verification limits

Hato counts only `verify` attempts, separately for each reviewer session. Code and plan reviews use the same rules. The default config is `"verify_limits": {"soft": 2, "hard": 3}`. Both values are positive integers with `soft <= hard`. Equal limits give a single final stop. Hato saves these settings with each new review.

Use `hato verify-limits --json` to inspect the effective `soft` and `hard` settings for a new review. Pass `--config FILE` to select another configuration. Use `hato verify-limits ID --json` (or `--session-id ID`) for the thresholds saved with an existing session, even if the configuration has since changed. The query consumes no round and starts no reviewer.

For example, this session has reached its soft limit and still has several rounds available.

```json
{
  "command": "verify-limits",
  "soft": 2,
  "hard": 5,
  "session_id": "example",
  "used": 2,
  "remaining": 3
}
```

| Condition | Result |
| --- | --- |
| At or above `soft`, below `hard` | `verify_limit: "soft"` and `can_verify: true`. A reminder suggests focusing any further round on high-impact fixes or blockers. |
| Final allowed round | `verify_limit: "hard"` and `can_verify: false`. The full review and normal exit codes are preserved. |
| Any requested ID is exhausted | Exit 1 with a top-level error before workspace preparation. No IDs in that batch consume a round. Other eligible IDs can still be used separately. `forget` remains available. |

Hato reserves a round in `review.json` under the review lock after preparing all snapshots and before launching reviewers. Invalid requests and preparation errors consume nothing. A timeout, CLI failure, interrupted run or failure to save the final result still counts. If the process stops before recording results, the reserved entry remains marked as failed.

## Storage & Snapshot Isolation

- **Private state**: Stored with `0600` permissions under `$XDG_STATE_HOME/hato` or `~/.local/state/hato` (override via absolute `HATO_STATE_DIR` outside the repo). `review.json` stores the checkout path, CLI/session mappings, requested model settings, review type, Git tree IDs, and per-run prompts/results (`runs`). Additional Git objects may contain uncommitted source, including sensitive files.
- **Retention** — Records expire after **7 idle days** and are pruned on later access. `hato forget ID` removes that session from the set of resumable IDs. The saved prompts, results and baseline remain until the last ID is removed. `--no-save` skips persistent Hato state. Native CLI history is managed by each CLI.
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
| [`internal/agent`](../internal/agent/agent.go) | CLI execution, event parsing, session checks and model discovery |
| [`internal/review`](../internal/review/review.go) | Parallel review orchestration and prompt layout |
| [`internal/session`](../internal/session/session.go) | Verification state, baselines, and locks |
| [`internal/workspace`](../internal/workspace/git.go) | CoW snapshots and environment isolation |

### Design References

- [T3 Code](https://github.com/pingdotgg/t3code/blob/9a3ba77954b78cf9a23c2eae511cef5a32ac7c0f/apps/server/src/vcs/worktreeCheckoutCache.ts)
- [Orca](https://github.com/stablyai/orca/blob/038684d3853e9916549084f05beb46c046714728/src/main/filesystem/macos-tree-clone.ts)
- [Worktrunk](https://github.com/max-sixty/worktrunk/blob/e705c7fc44513ee96e4c9e1a75ed7dbeabebd03a/src/commands/step/copy_ignored.rs)
- [codex-review](https://github.com/cloudsignal/codex-review)
- [OpenCode](https://github.com/anomalyco/opencode/blob/dev/packages/core/src/snapshot.ts)
