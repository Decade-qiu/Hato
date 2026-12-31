package cli

const trustNotice = `
Use trusted repositories only. Snapshots include ignored files such as .env.
Hato disables reviewer CLI sandboxes and approval prompts.
`

const usage = `Hato runs independent reviews with codex, agy and claude.

Usage
  hato COMMAND [arguments] [options]

Reviews
  review-code [AGENT...]   Review working changes, a branch or a commit
  review-plan [AGENT...]   Review a plan from a file, stdin or text
  verify ID [ID...]        Recheck fixes in the original conversations
  forget ID [ID...]        Remove local verification state

Inspection
  instructions             Show the configured review and verify guidelines
  verify-limits [ID]       Show current limits or a session's remaining rounds
  model list [AGENT...]    List available models and effort levels

For new reviews, name reviewers or set agents in ~/.config/hato/config.json.
Keep session_id when can_verify is true. Use those IDs with hato verify.
All commands accept --config FILE and --json. Use --json=false for text.
Run hato COMMAND -h for details.
` + trustNotice

const reviewerOptions = `  --model [AGENT=]ID      Use AGENT=ID when selecting multiple reviewers
  --effort [AGENT=]LEVEL  Set effort for all or one agent. Use - to clear it
  --reuse DIR             Require a Git-ignored directory relative to the repo
  --timeout DURATION      Per reviewer, default 20m
  --json                  One report on stdout, progress on stderr
  --config FILE           Select a config file for this run
`

const newReviewOptions = `  --repo DIR              Use the repository containing DIR
  --no-save               Skip saving Hato's verification state
` + reviewerOptions + `
Use hato instructions to check guidelines before adding --prompt.
Use hato model list to see available model IDs and effort levels.
` + trustNotice

func usageFor(command string) string {
	switch command {
	case "review-code":
		return `hato review-code [AGENT...] [options]

Review staged, unstaged and non-ignored untracked changes by default.
A clean tree keeps that scope. Use --commit HEAD for the latest commit.
Choose at most one revision option. Both exclude uncommitted source edits.

  --base REF              Review the branch diff from the merge base to HEAD
  --commit REF            Review a single commit at its revision
  --prompt TEXT|-         Optional review focus. Use - for stdin
` + newReviewOptions
	case "review-plan":
		return `hato review-plan [AGENT...] --plan FILE|- [options]
hato review-plan [AGENT...] --prompt TEXT|- [options]

Include the current checkout when inside Git or when --repo is set.
Otherwise the reviewer gets an empty repository. Only one input may use stdin.

  --plan FILE|-           Read the full plan from a file or stdin (-)
  --prompt TEXT|-         Review focus with --plan, otherwise the plan itself
` + newReviewOptions
	case "verify":
		return `hato verify ID [ID...] [options]

Resume sessions from one review. Code checks compare the first snapshot
with the current checkout. Plan checks require the full revised plan.
Omit --repo and --reuse for standalone plans. Only one input may use stdin.
Model and effort default to the original review's settings.

  --session-id ID         Alternative to a positional ID, repeatable
  --plan FILE|-           Revised plan from a file or stdin (-), plans only
  --prompt TEXT|-         Optional new evidence or focus. Use - for stdin
  --repo DIR              Must resolve to the original checkout if supplied
` + reviewerOptions + `
The soft reminder can span multiple rounds. At the hard limit, can_verify
becomes false. An exhausted ID blocks the entire request before launch.
Use hato verify-limits ID to check remaining rounds.
Exit 0 means all reviewers responded. Read their reviews to judge the fixes.
` + trustNotice
	case "instructions":
		return `hato instructions [--json] [--config FILE]

Show the guidelines Hato adds to review and verify prompts. Use the same
config as the intended run. This command starts no reviewer.
JSON fields review and verify contain empty strings for missing guidelines.
`
	case "verify-limits":
		return `hato verify-limits [ID] [--json] [--config FILE]

Without an ID, show the configured soft and hard limits for new reviews.
With an ID, show its saved limits and the rounds used and remaining.
This query starts no reviewer and consumes no round.

  --session-id ID         Alternative to a positional ID
`
	case "forget":
		return `hato forget ID [ID...] [--json] [--config FILE]

Remove session IDs from one review. The shared run history and baseline
remain until the last ID is removed. Native CLI history stays intact.

  --session-id ID         Alternative to a positional ID, repeatable
`
	case "model", "model list":
		return `hato model list [AGENT...] [options]

Query model IDs and effort levels without sending a review prompt.
Omit AGENT to query codex, agy and claude regardless of configured reviewers.
Exit 1 can include partial results.

  --timeout DURATION      Per CLI, default 20s
  --json                  One catalog report on stdout
  --config FILE           Select a config file for this run
`
	default:
		return usage
	}
}
