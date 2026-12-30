---
name: hato-skill
description: Use Hato for independent code or plan reviews with Codex, Antigravity (agy) or Claude Code, and to verify fixes in earlier Hato sessions. Skip ordinary local code reading and reviews already launched by Hato.
---

# Hato

If `HATO_REVIEW=1`, do the review directly.

Hato runs each reviewer in its own disposable copy of the repository (deleted after the run, never merged back) with CLI sandboxes and approvals disabled. Use Hato only with trusted repositories and authorized providers: copies include ignored files such as `.env`, reviewers can still reach host or external resources, and each CLI uses its own account and quota.

## Common commands

Run from the target checkout (or pass `--repo DIR`) and prefer `--json`. Name requested reviewers together to run them in parallel; if the user does not specify reviewers, omit their names to use configured defaults (exits 2 if none are configured). Run `hato -h` or `hato COMMAND -h` for full options.

```sh
hato review-code codex agy --json --prompt 'Check retry handling after a timeout.'
hato review-code codex claude --base origin/main --json --prompt 'Check upgrades from the previous schema.'
hato review-plan agy --plan docs/migration.md --json --prompt 'Check rollback safety after the first write.'
hato verify "$CODEX_ID" "$AGY_ID" --json --prompt 'The worker now reuses the key; recheck concurrent delivery.'
hato verify "$PLAN_ID" --plan docs/migration.md --json
hato model list codex agy --json
```

### Prompts and plans

Reviewers do not see the parent chat. Provide enough context for an independent review:

- Pass through the user's review focus, intended behavior, constraints and relevant entry points. Do not add an unrequested review checklist or output template.
- Avoid leading prompts that assume a conclusion (e.g. "confirm X is a bug"); ask neutral questions so reviewers give independent opinions.
- When relevant, name specific test commands to run or external services/databases not to touch.
- Omit secrets, full diffs, absolute paths to the original checkout and boilerplate review-only instructions (Hato already handles scope and read-only framing).

For multi-line prompts, use `--prompt -` with a quoted heredoc to prevent shell expansion:

```sh
hato review-code codex agy --json --prompt - <<'PROMPT'
A client may retry a payment after a timeout, and one idempotency key should produce a single charge.
Check the handler and retry worker, including concurrent delivery. Run unit tests only; do not call external services.
PROMPT
```

For plans, pass the full text via `--plan FILE` or `--plan -` and use `--prompt` for focus or questions (without `--plan`, `review-plan` treats `--prompt` itself as the plan). Inside a Git repository (or with `--repo DIR`), reviewers also receive a snapshot of the current working tree to check the plan against the code; outside Git without `--repo`, they get an empty repository. Only one input may read stdin; files and stdin must be nonempty UTF-8 up to 4 MiB.

### Code scope

Check `git status --short --branch` first. Mentioning a branch in `--prompt` does not change scope.

| Requested scope | Flags |
| --- | --- |
| Pending edits | Omit both flags (staged, unstaged and non-ignored untracked files). A clean tree does not fall back to `HEAD`. |
| Committed branch or PR changes | `--base REF` (diff from merge base with `HEAD` to `HEAD`). |
| One commit (or latest commit on a clean tree) | `--commit REF` (e.g. `--commit HEAD`). |

Confirm the target branch from the request or PR metadata — upstream can point to the feature branch itself. For a PR into `origin/main`, check `git merge-base HEAD origin/main` and preview `git diff --stat origin/main...HEAD`. Hato uses local refs only (no fetch); resolve missing or stale refs first.

`--base` and `--commit` are mutually exclusive, exclude pending source edits and fail on empty values. Omit unused flags entirely; review committed and pending edits in separate runs if both are requested.

## Reading results

Reviews and verification show progress on stderr, including an update every 30 seconds while waiting. **Wait for the final report** before comparing findings or acting on them. With `--json`, parse stdout alone as one JSON object, even on a nonzero exit.

```json
{
  "command": "review-code",
  "results": [{
    "agent": "codex", "ok": true, "duration_ms": 18200,
    "session_id": "abc123", "can_verify": true,
    "review": "worker.go:57 retries a payment without its original key. A timeout can lead to a duplicate charge."
  }]
}
```

- Check the top-level `error` and every entry in `results[]` in request order. Early failures can omit `results`. A failed CLI has its own `error` and other reviewers may still return useful findings.
- `ok: true` means the call succeeded. Read the free-form `review` and any `warning` about blocked checks or unavailable verification. Optional `model` and `effort` record the requested settings. For verification, also check `verdict`.
- Keep `session_id` paired with its reviewer and review run only when `can_verify` is `true` (an ID can still appear on failed or `--no-save` runs).
- Hato converts temporary checkout paths to repository-relative paths. Check citations against the reviewed revision, run targeted checks where practical, merge duplicates and note disagreements or coverage gaps. For a review-only request, report findings, blocked checks and reusable IDs, then stop.

## Verifying fixes

Use `verify` to resume the original sessions after fixing findings or supplying missing evidence. Start a fresh review for unrelated changes or expired sessions.

1. Confirm the intended branch in the **original checkout**. If fixes are in scope, edit and test there. For a verification-only request, check the existing changes. Hato remembers the checkout path and rebuilds reviewers' copies automatically.
2. Pass the requested reviewers' `session_id` values with `can_verify: true` from **one review** in a **single** `hato verify` call. You can also repeat `--session-id ID`. Hato infers the reviewers and locks the review while running. Verify separate reviews in separate calls. Use the same CLI accounts and history.
3. For code, omit `--base` and `--commit`: Hato compares the **first reviewed snapshot** against current commits, staged contents and working files (including non-ignored new files). For plans, pass the **full revision** via `--plan FILE` or `--plan -`.
4. Use optional `--prompt` to point out fixes, relevant tests or disputed findings (Hato already asks reviewers for per-finding status, evidence and a final verdict).

Check `verdict` on each successful verify result:
- `verified`: all prior findings addressed with no new blockers — confirm across all requested reviewers before reporting success.
- `unresolved`: an issue or regression remains — confirm it, fix if authorized and reuse the same IDs.
- `inconclusive`: missing evidence, invalid verdict or a denied tool — inspect `warning`, resolve blockers or add context before retrying, or report remaining uncertainty.

Exit codes: `0` all reviews returned or all verifications passed; `3` all verify calls returned `ok` with at least one `unresolved` or `inconclusive`; `1` runtime failure (takes precedence over `3`, may contain partial results); `2` invalid input or config; `130` interrupted.

## Config, models and flags

- **Config**: one optional JSON object from `--config FILE`, else `HATO_CONFIG`, else `$XDG_CONFIG_HOME/hato/config.json` (if absolute) or `~/.config/hato/config.json`. Optional keys: `agents`, `json`, `timeout`, `no_save`, `instructions`, `providers` (`{model, effort}` keyed by `codex`, `agy`, `claude`). Explicit agent names replace `agents`; `--prompt` leads as `Review Focus` ahead of `Target Scope` and `General Guidelines` (which include built-in read-only rules followed by `instructions`).
- **Models and effort**: inspect `results[].models[].id` and `efforts` via `hato model list [AGENT...] --json`. Use `--model ID` (single reviewer) or repeat `--model AGENT=ID`; `--effort LEVEL` applies to all and `--effort AGENT=LEVEL` takes priority for that agent (targeting an unselected agent exits 2). Model and effort inherit independently from config or, on `verify`, the original review; clear an inherited effort with `--effort -` or `--effort AGENT=-` (needed when a model's `efforts` list is empty).
- **Repo and reuse**: `--repo DIR` selects a checkout (`verify` defaults to the saved checkout, rejects a different one, and rejects `--repo`/`--reuse` for standalone plans). Plan paths resolve from the caller's directory. Repeat `--reuse DIR` to assert that a repo-relative Git-ignored directory exists (ignored files already copy automatically).
- **Output, timeout and state** — `--timeout DURATION` overrides the per-CLI deadline (default `20m` for review and verification, `20s` for `model list`). `--json=false` writes Markdown to stdout and diagnostics/session IDs to stderr. `--no-save` skips verification state (`--no-save=false` overrides config). Records expire after 7 idle days. `hato forget ID [ID...]` removes Hato's records for one review, releasing the baseline on the last ID and preserving native CLI history.
