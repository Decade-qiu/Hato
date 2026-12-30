package cli

const usage = `Hato runs parallel reviews with codex, agy and claude.

  hato review-code codex claude --json --prompt 'Check cancellation races'
  hato review-plan agy --plan design.md --json
  hato verify ID [ID...] --json
  hato forget ID [ID...]
  hato model list [AGENT...] --json

Reviews and verification report progress on stderr and return results together.
Use --prompt - for stdin. Keep session_id when can_verify is true.
Override --model [AGENT=]ID and --effort [AGENT=]LEVEL as needed.
Run hato COMMAND -h for command-specific options.
Set defaults in ~/.config/hato/config.json or use --config FILE.

Trusted repos only. Reviews copy ignored files and skip CLI sandboxes and approvals.
`

const reviewOptions = `
  --prompt TEXT|-         Task focus, or - to read stdin
  --model [AGENT=]ID      Use AGENT=ID for multiple reviewers
  --effort [AGENT=]LEVEL  Set effort or use - to clear inherited effort
  --repo DIR              Select the repository (verify requires the original)
  --reuse DIR             Require an ignored directory in the snapshot
  --timeout DURATION      Per CLI, default 20m
  --json                  One final report on stdout, progress on stderr
  --config FILE           Override the global config

Repeat scoped flags as needed. Get IDs and levels with hato model list.
Trusted repos only. Copies include ignored files. CLI sandboxes and approvals are off.
`

func usageFor(command string) string {
	switch command {
	case "review-code":
		return `hato review-code [AGENT...] [options]

Review staged, unstaged and non-ignored untracked files by default.
  --base REF              Review commits from the merge base to HEAD
  --commit REF            Review a single commit at its revision
  --no-save               Skip saving local verification state
` + reviewOptions
	case "review-plan":
		return `hato review-plan [AGENT...] --plan FILE|- [options]

Read a plan from a file or stdin. Without --plan, --prompt supplies the plan.
Only one input may use stdin. Plans outside Git use an empty repository.
  --no-save               Skip saving local verification state
` + reviewOptions
	case "verify":
		return `hato verify ID [ID...] [options]

Resume session IDs from one review against the latest working files.
  --session-id ID         Alternative to a positional ID, repeatable
  --plan FILE|-           Required for a revised plan

Model and effort inherit the original review. Exit 0 means all verified,
3 means unresolved or inconclusive, 1 means a failure, 2 means invalid input.
` + reviewOptions
	case "forget":
		return `hato forget ID [ID...] [--json] [--config FILE]

Remove Hato's verification data for sessions from one review.
The last ID releases the baseline. Native CLI history stays intact.
`
	case "model", "model list":
		return `hato model list [AGENT...] [--json] [--timeout 20s] [--config FILE]

Query the installed CLIs without sending a review prompt. Defaults to all
three agents. Use the reported model ID and one of its listed effort levels.
If no levels are listed, clear any inherited effort with --effort -.
Exit 1 can include partial results.
`
	default:
		return usage
	}
}
