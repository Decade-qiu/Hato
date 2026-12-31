---
name: hato-skill
description: Use Hato for independent code or plan reviews with Codex, Antigravity (agy) or Claude Code, and to verify fixes in earlier Hato sessions. Skip ordinary local code reading and reviews already launched by Hato.
---

# Hato

If `HATO_REVIEW=1`, do the review directly.

Use trusted repositories and authorized providers only. Reviewers get disposable copies including ignored files such as `.env`. Sandboxes and approvals are disabled. CLIs can reach the host and external services using their own accounts and quota.

## Common commands

Run from the checkout or pass `--repo DIR`. Prefer `--json`. Name requested reviewers together for parallel review. Otherwise omit names to use configured defaults (exit 2 if none). See `hato COMMAND -h` for options.

```sh
hato instructions --json
hato review-code codex agy --json
hato review-code codex claude --base "$BASE" --json
hato review-plan agy --plan "$PLAN" --json
hato verify "$CODEX_ID" "$AGY_ID" --json
hato verify "$PLAN_ID" --plan "$REVISED_PLAN" --json
hato model list codex agy --json
```

### Prompts and plans

Before drafting `--prompt`, read `hato instructions --json` with the same `--config` if specified. Check `review` or `verify` for the current phase. Avoid repeating or contradicting those guidelines. Hato sends these sections in order, omitting empty ones.

```text
## Review Focus
<your optional --prompt>

## Target Scope
<Hato's code scope, comparison commands or full plan>

## General Guidelines
<the user's instructions.review or instructions.verify>
```

- **First review** — Reviewers cannot see the parent chat. Briefly add any user goals or context missing from the scope and guidelines. Keep the wording neutral. Omit `--prompt` if those sections suffice.
- **Verify** — The same conversation resumes. Skip recaps of earlier findings and fixes. Add new evidence or a focused question when useful.
- **Every call** — Hato adds only the target scope. Leave out secrets, absolute checkout paths, file inventories and full diffs.
- **Plans** — Pass the full plan via `--plan FILE|-`. Without it, `review-plan` treats `--prompt` as the plan. Reviewers get the current checkout if available, otherwise an empty repo. Only one input may use stdin. Use a quoted heredoc for multiline text. Files and stdin must be nonempty UTF-8 up to 4 MiB.

### Code scope

Check `git status --short --branch` first. Mentioning a branch in `--prompt` does not change scope.

| Requested scope | Flags |
| --- | --- |
| Pending edits | Omit both flags (staged, unstaged and non-ignored untracked files). A clean tree does not fall back to `HEAD`. |
| Committed branch or PR changes | `--base REF` compares the common ancestor of `REF` and `HEAD` with `HEAD`. |
| A single commit | `--commit REF`. Use `HEAD` for the latest commit. |

Confirm the base from the request or PR metadata. Upstream can point to the feature branch. Hato uses local refs only. Check the merge base and diff summary before reviewing a branch.

`--base` and `--commit` are mutually exclusive and reject empty values. Review committed and pending edits separately.

## Reading results

**Wait for the final report.** Progress goes to stderr every 30 seconds. Parse JSON from stdout even on nonzero exit. Check top-level `error` and every available `results[]` entry. A failed reviewer can coexist with useful results.

- `ok` indicates CLI success. Read `review`, `warning` and `error` to judge the findings yourself. Keep `session_id` with its reviewer and run only while `can_verify` is true.
- Check repository-relative citations, merge duplicates and note disagreements or blocked checks. For review-only requests, report findings and reusable IDs, then stop.

## Verifying fixes

0. **Triage before fixing.** Reviewers can be wrong. Check whether each issue can occur under the project's actual constraints. Weigh likelihood and impact before acting. Skip false positives, low-value edge cases and unnecessary defensive changes.
1. Confirm the branch. If authorized, fix and test in the **original checkout**. For verification-only requests, check existing changes.
2. Pass eligible IDs from **one review** together. Use the same CLI accounts and history. Omit `--base` and `--commit`. Hato compares the first snapshot with current commits, staged and working files. Plans require the full revision via `--plan FILE|-`.
3. Compare each reviewer's evidence with the earlier findings. Explain what is fixed, what remains and any uncertainty. A further round is useful when a material fix or new evidence warrants confirmation.
4. Check `verify_round` and `verify_limit`. The `soft` reminder can span multiple rounds. Focus further checks on important fixes when useful. At `hard`, `can_verify` is false. Report remaining risks. To see a session's thresholds and remaining rounds, use `hato verify-limits ID --json`. Omit the ID to see the current configuration.

| Exit | Meaning |
| --- | --- |
| 0 | The command succeeded. Assess the review text for remaining issues. |
| 1 | Runtime failure or exhausted ID, possibly partial results |
| 2 / 130 | Invalid input or config / interrupted |

## Config, models and flags

- **Config** — Hato reads `--config FILE`, `HATO_CONFIG`, or the default `$XDG_CONFIG_HOME/hato/config.json` (otherwise `~/.config/hato/config.json`). Keys include `agents`, `json`, `timeout`, `no_save`, `instructions`, `verify_limits` and `providers`. Explicit reviewers replace `agents`.
- **Models** — Check `results[].models[].id` and `efforts` with `hato model list --json`. Use `--model ID` for one reviewer or repeat `--model AGENT=ID`. Scoped `--effort AGENT=LEVEL` overrides `--effort LEVEL`. Both inherit independently from config or the original review. Clear unsupported effort with `--effort -` or `--effort AGENT=-`.
- **Repo** — Verify uses the saved checkout. Standalone plan verification rejects `--repo` and `--reuse`. Plan paths resolve from the caller's directory. `--reuse DIR` checks that a repo-relative ignored directory exists.
- **Output and state** — `--timeout` defaults to `20m` per reviewer and `20s` for model discovery. `--json=false` gives Markdown reviews with diagnostics on stderr. `--no-save` skips verification state. Records expire after 7 idle days. `hato forget ID [ID...]` removes selected IDs. Shared history remains until the last ID is removed. Native CLI history stays intact.
