package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hato/internal/config"
)

func TestCommandTimeoutDefaults(t *testing.T) {
	t.Setenv("HATO_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for command, want := range map[string]time.Duration{
		"review-code agy":                 20 * time.Minute,
		"review-plan codex --prompt plan": 20 * time.Minute,
		"verify previous":                 20 * time.Minute,
		"model list":                      20 * time.Second,
	} {
		o, err := parse(strings.Fields(command))
		if err != nil || o.Timeout != want {
			t.Errorf("%s: timeout %s, want %s, err %v", command, o.Timeout, want, err)
		}
	}
}

func TestVerifyLimitConfig(t *testing.T) {
	stubs(t, nil)
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json")
	for _, tc := range []struct {
		input string
		want  config.VerifyLimits
	}{
		{"", config.VerifyLimits{Soft: 2, Hard: 3}},
		{`{"verify_limits":{"hard":5}}`, config.VerifyLimits{Soft: 2, Hard: 5}},
		{`{"verify_limits":{"soft":1,"hard":1}}`, config.VerifyLimits{Soft: 1, Hard: 1}},
	} {
		if tc.input != "" {
			write(t, path, tc.input)
		}
		for _, args := range [][]string{{"review-code", "codex"}, {"verify", "session"}} {
			o, err := parse(args)
			if err != nil || o.VerifyLimits != tc.want {
				t.Fatalf("%v with %s: got %+v, %v", args, tc.input, o.VerifyLimits, err)
			}
		}
	}
}

func TestConfigDefaultsAndFlagPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HATO_CONFIG", "")
	write(t, home+"/.config/hato/config.json", `{
		"agents":["codex-cli","claude"],"timeout":"18m","json":true,"no_save":true,
		"instructions":{"review":"Include file and line references."},
		"providers":{"codex":{"model":"code-v1","effort":"high"},"claude":{"model":"opus[1m]"}}
	}`)
	o, err := parse([]string{"review-code", "--prompt", "Look for races"})
	if err != nil || !slices.Equal(o.Agents, []string{"codex", "claude"}) || !o.json || !o.NoSave || o.Timeout != 18*time.Minute {
		t.Fatal(o, err)
	}
	if o.Providers["codex"] != (config.Selection{Model: "code-v1", Effort: "high"}) || o.Providers["claude"] != (config.Selection{Model: "opus[1m]"}) {
		t.Fatal(o)
	}
	prompt := o.Instructions("review")
	focusIdx := strings.Index(prompt, "## Review Focus\nLook for races")
	scopeIdx := strings.Index(prompt, "## Target Scope\nreview")
	guideIdx := strings.Index(prompt, "## General Guidelines\n")
	customIdx := strings.Index(prompt, "Include file and line references.")
	if focusIdx != 0 || scopeIdx <= focusIdx || guideIdx <= scopeIdx || customIdx <= guideIdx {
		t.Fatal(prompt)
	}
	o, err = parse([]string{"review-plan", "claude-code", "--prompt", "plan", "--json=false", "--no-save=false", "--timeout", "1m", "--effort", "max", "--model", "other-model"})
	if err != nil || o.json || o.NoSave || o.Timeout != time.Minute || !slices.Equal(o.Agents, []string{"claude"}) || o.Providers["claude"] != (config.Selection{Model: "other-model", Effort: "max"}) {
		t.Fatal(o, err)
	}
	o, err = parse([]string{"review-code", "--effort", "claude=low", "--effort", "medium", "--model", "codex=code-v2"})
	if err != nil || o.Providers["codex"] != (config.Selection{Model: "code-v2", Effort: "medium"}) || o.Providers["claude"] != (config.Selection{Model: "opus[1m]", Effort: "low"}) {
		t.Fatal(o, err)
	}

	write(t, home+"/env.json", `{"agents":["agy"]}`)
	t.Setenv("HATO_CONFIG", home+"/env.json")
	o, err = parse([]string{"review-code"})
	if err != nil || o.json || !slices.Equal(o.Agents, []string{"agy"}) {
		t.Fatal(o, err)
	}
	write(t, home+"/other.json", `{"agents":["claude"]}`)
	o, err = parse([]string{"--config", home + "/other.json", "review-code"})
	if err != nil || !slices.Equal(o.Agents, []string{"claude"}) {
		t.Fatal(o, err)
	}
}

func TestConfiguredReviewAndVerify(t *testing.T) {
	root := testRepo(t)
	t.Chdir(root)
	trace := t.TempDir()
	t.Setenv("TRACE", trace)
	const stub = `
name=$(basename "$0")
printf '%s\n' "$@" >"$TRACE/$name.args"
cat >"$TRACE/$name.input"
reply="original"
case "$*" in
  *"resume cx -"*) reply='checked' ;;
  *"--resume cc"*) reply='checked' ;;
  *"--conversation ag"*) reply='checked' ;;
esac
case "$name" in
  codex)
    echo '{"type":"thread.started","thread_id":"cx"}'
    printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$reply"
    echo '{"type":"turn.completed"}' ;;
  claude) printf '{"session_id":"cc","result":"%s"}\n' "$reply" ;;
  agy) printf '{"event":"result","result":{"conversation_id":"ag","status":"SUCCESS","response":"%s"}}\n' "$reply" ;;
esac`
	stubs(t, map[string]string{"codex": stub, "claude": stub, "agy": stub})
	path := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json")
	write(t, path, `{"agents":["codex","agy","claude"],"json":true,"instructions":{"review":"Always cite lines.","verify":"Check regressions."},
		"providers":{"codex":{"model":"test-code","effort":"xhigh"},"agy":{"model":"test-gemini"},"claude":{"model":"opus[1m]","effort":"medium"}}}`)
	var out, diag bytes.Buffer
	if code := Run(t.Context(), []string{"review-code", "--prompt", "Focus here.", "--effort", "agy=low"}, nil, &out, &diag); code != 0 || !strings.Contains(diag.String(), "3/3 done") {
		t.Fatal(code, out.String(), diag.String())
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || len(r.Results) != 3 {
		t.Fatal(err, out.String())
	}
	want := map[string]config.Selection{
		"codex":  {Model: "test-code", Effort: "xhigh"},
		"agy":    {Model: "test-gemini", Effort: "low"},
		"claude": {Model: "opus[1m]", Effort: "medium"},
	}
	check := func(r Report) {
		t.Helper()
		for _, item := range r.Results {
			args := read(t, trace+"/"+item.Agent+".args")
			s := want[item.Agent]
			if item.Selection != s || !strings.Contains(args, "--model\n"+s.Model+"\n--effort\n"+s.Effort+"\n") || strings.Contains(args, "Focus here.") {
				t.Fatal(item, args)
			}
		}
	}
	check(r)
	input := read(t, trace+"/codex.input")
	if !strings.HasPrefix(input, "## Review Focus\nFocus here.") || !strings.HasSuffix(input, "## General Guidelines\nAlways cite lines.") || strings.Contains(input, "Check regressions.") {
		t.Fatal("missing instructions:", input)
	}
	write(t, path, `{"agents":["claude"],"no_save":true,"instructions":{"review":"Review only.","verify":"Recheck the risk."},"providers":{"codex":{"model":"unrelated"}}}`)
	r = jsonRun(t, 0, "", "verify", "cc", "cx", "ag")
	check(r)
	input = read(t, trace+"/codex.input")
	if !strings.HasSuffix(input, "## General Guidelines\nRecheck the risk.") || strings.Contains(input, "Review only.") || strings.Contains(input, "Always cite lines.") {
		t.Fatal(input)
	}
	jsonRun(t, 2, "", "verify", "cx", "--effort", "claude=high")
	jsonRun(t, 2, "", "verify", "cx", "ag", "--model", "test-code")
	want["claude"] = config.Selection{Model: "haiku", Effort: "low"}
	r = jsonRun(t, 0, "", "verify", "cc", "--model", "haiku", "--effort", "low")
	check(r)
	want["claude"] = config.Selection{Model: "opus[1m]", Effort: "medium"}
	check(jsonRun(t, 0, "", "verify", "cc"))
	jsonRun(t, 0, "", "forget", "cc", "ag", "cx")
}

func TestClearInheritedEffort(t *testing.T) {
	root := testRepo(t)
	t.Chdir(root)
	stubs(t, map[string]string{"claude": `
case "$*" in
  *"--model haiku"*"--effort"*) echo "unsupported effort" >&2; exit 1 ;;
  *"--model haiku"*) ;;
  *"--model opus --effort medium"*) ;;
  *) exit 2 ;;
esac
printf '%s\n' '{"session_id":"saved","result":"Checked."}'`})
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json"),
		`{"agents":["claude"],"providers":{"claude":{"model":"opus","effort":"medium"}}}`)
	jsonRun(t, 0, "", "review-code")
	// Model and effort normally inherit independently.
	if r := jsonRun(t, 1, "", "verify", "saved", "--model", "haiku"); r.Results[0].Effort != "medium" {
		t.Fatal(r)
	}
	r := jsonRun(t, 0, "", "verify", "saved", "--model", "haiku", "--effort", "claude=-", "--effort", "high")
	if item := r.Results[0]; item.Effort != "" || item.Model != "haiku" {
		t.Fatal(item)
	}
	if r := jsonRun(t, 0, "", "verify", "saved"); r.Results[0].Effort != "medium" {
		t.Fatal(r)
	}
	jsonRun(t, 0, "", "forget", "saved")
	r = jsonRun(t, 0, "", "review-code", "--model", "haiku", "--effort", "-")
	if r.Results[0].Effort != "" {
		t.Fatal(r)
	}
}

func TestBadConfigAndModelFlags(t *testing.T) {
	stubs(t, nil)
	path := filepath.Join(t.TempDir(), "settings.json")
	for _, contents := range []string{"", "null", "{", "{} {}", `{"agents":["other"]}`, `{"agents":["agy","agy-cli"]}`,
		`{"verify_limits":{"soft":0}}`, `{"verify_limits":{"hard":-1}}`, `{"verify_limits":{"soft":4,"hard":3}}`,
		`{"timeout":"never"}`, `{"timeout":"0s"}`, `{"json":"true"}`, `{"providers":{"other":{}}}`,
		`{"providers":{"codex":{"effrot":"high"}}}`, `{"providers":{"claude":{"model":"--resume"}}}`} {
		write(t, path, contents)
		r := jsonRun(t, 2, "", "review-code", "codex", "--config", path)
		if !strings.Contains(r.Error, path) {
			t.Fatal(contents, r)
		}
	}
	for _, args := range [][]string{
		{"review-code", "codex", "--config", path + ".missing"},
		{"review-code", "codex", "claude", "--model", "ambiguous"},
		{"review-code", "codex", "--effort", "none=high"},
		{"review-code", "codex", "--model", "claude=other"},
		{"review-code", "codex", "--model", "codex="},
		{"review-code", "codex", "--model", "--malformed"},
		{"review-code", "codex", "--effort", "low", "--effort", "high"},
		{"review-code", "codex", "--model", "codex=one", "--model", "codex-cli=two"},
		{"forget", "id", "--effort", "high"}, {"model", "list", "--model", "unused"}, {"model", "list", "--repo", "."}, {"model", "list", "no-such-agent"}, {"model"},
	} {
		if r := jsonRun(t, 2, "", args...); r.Error == "" || len(r.Results) != 0 {
			t.Fatal(args, r)
		}
	}
}

func TestHelpDoesNotRequireConfigOrCLI(t *testing.T) {
	t.Setenv("HATO_CONFIG", filepath.Join(t.TempDir(), "missing"))
	t.Setenv("PATH", t.TempDir())
	for command, want := range map[string][]string{
		"":              {"review-code", "review-plan", "verify ID", "forget ID", "instructions", "verify-limits", "model list"},
		"review-code":   {"--base", "--commit HEAD", "--no-save"},
		"review-plan":   {"[AGENT...] --plan", "[AGENT...] --prompt", "--no-save"},
		"verify":        {"--session-id", "--plan", "--effort", "verify-limits ID", "can_verify"},
		"forget":        {"forget ID", "--session-id"},
		"model":         {"model list", "--timeout"},
		"model list":    {"--timeout DURATION", "20s"},
		"instructions":  {"review", "verify"},
		"verify-limits": {"[ID]", "--session-id", "remaining"},
	} {
		for _, flag := range []string{"-h", "--help"} {
			var out, diag bytes.Buffer
			code := Run(t.Context(), append(strings.Fields(command), flag), nil, &out, &diag)
			if code != 0 || diag.Len() != 0 {
				t.Fatal(command, flag, code, diag.String())
			}
			for _, part := range append(want, "--json", "--config") {
				if !strings.Contains(out.String(), part) {
					t.Errorf("hato %s %s missing %q", command, flag, part)
				}
			}
			if command == "model list" && strings.Contains(out.String(), "--effort") {
				t.Error("model list help suggests an unsupported flag")
			}
		}
	}
}

func TestJSONAfterFlagErrors(t *testing.T) {
	stubs(t, nil)
	settings := filepath.Join(t.TempDir(), "defaults.json")
	write(t, settings, `{"json":true}`)
	for _, args := range [][]string{
		{"review-code", "codex", "--model", "unknown=bad", "--json"},
		{"review-code", "codex", "--effort", "codex=", "--config", settings},
		{"review-code", "codex", "--timeout", "invalid", "--json"},
		{"model", "list", "--typo", "--json"},
	} {
		var out, diag bytes.Buffer
		code := Run(t.Context(), args, nil, &out, &diag)
		var r Report
		if code != 2 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &r) != nil || r.Error == "" {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}
