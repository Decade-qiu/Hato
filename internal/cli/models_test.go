package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"hato/internal/agent"
)

func TestModelListNativeCatalogs(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, map[string]string{
		"codex": `
test "$*" = "debug models"
echo '{"models":[{"slug":"example-v2","visibility":"list","default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"},{"effort":"future"}]},{"slug":"hidden","visibility":"hide"}]}'`,
		"agy": `
test "$*" = "models"
echo "Fetching available models..." >&2
printf 'gemini-test-high\tGemini Test (High)\ngemini-test-low\tGemini Test (Low)\n'
printf 'gemini-pro-orchestrator-neon\tOrchestrator (Neon)\n'
printf 'gemini-pro-orchestrator\tOrchestrator (Carbon)\n'
printf 'custom-max\tCustom model\n'`,
		"claude": `
case "$*" in *"--dangerously"*) exit 4 ;; esac
case "$*" in *"--no-session-persistence"*) ;; *) exit 5 ;; esac
input=$(cat)
echo "$input" | grep -q '"subtype":"initialize"'
case "$input" in *'"user"'*) exit 6 ;; esac
echo '{"type":"system","private":"sensitive"}'
echo '{"type":"control_response","response":{"request_id":"catalog","subtype":"success","response":{"account":{"email":"sensitive"},"models":[{"value":"opus[1m]","supportedEffortLevels":["medium","max"]},{"value":"haiku"}]}}}'`,
	})
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json"), `{"json":true,"agents":["codex"],"providers":{"codex":{"model":"irrelevant"}}}`)
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"model", "list"}, nil, &out, &diag)
	if code != 0 || diag.Len() != 0 || strings.Contains(out.String(), "sensitive") || strings.Contains(out.String(), "hidden") {
		t.Fatal(code, out.String(), diag.String())
	}
	var r struct {
		Command string
		Results []agent.Catalog
	}
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Command != "model list" || len(r.Results) != 3 {
		t.Fatal(err, out.String())
	}
	c, a, l := r.Results[0], r.Results[1], r.Results[2]
	if c.Agent != "codex" || len(c.Models) != 1 || c.Models[0].DefaultEffort != "medium" || !slices.Equal(c.Models[0].Efforts, []string{"low", "medium", "future"}) {
		t.Fatal(c)
	}
	if a.Agent != "agy" || len(a.Models) != 4 || a.Models[0].ID != "gemini-test" || !slices.Equal(a.Models[0].Efforts, []string{"low", "high"}) || a.Models[0].Variants["high"] != "gemini-test-high" || a.Models[1].ID != "gemini-pro-orchestrator-neon" || len(a.Models[1].Efforts) > 0 || a.Models[3].ID != "custom-max" {
		t.Fatal(a)
	}
	if l.Agent != "claude" || len(l.Models) != 2 || l.Models[0].ID != "opus[1m]" || !slices.Equal(l.Models[0].Efforts, []string{"medium", "max"}) || l.Models[1].Efforts == nil || len(l.Models[1].Efforts) != 0 {
		t.Fatal(l)
	}
	out.Reset()
	code = Run(t.Context(), []string{"model", "list", "claude,agy", "--json=false"}, nil, &out, &diag)
	if code != 0 || diag.Len() != 0 || strings.Contains(out.String(), "codex") || !strings.Contains(out.String(), "medium, max") || strings.Index(out.String(), "claude") > strings.Index(out.String(), "agy") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestModelListPartialFailure(t *testing.T) {
	stubs(t, map[string]string{
		"codex":  `echo 'not a catalog'`,
		"agy":    `printf 'later-low\tLater (Low)\n'`,
		"claude": `echo 'private diagnostic' >&2; sleep 10`,
	})
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"model", "list", "claude", "agy", "codex", "--json", "--timeout", "500ms"}, nil, &out, &diag)
	var r struct{ Results []agent.Catalog }
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || code != 1 || diag.Len() != 0 || len(r.Results) != 3 || strings.Contains(out.String(), "private diagnostic") {
		t.Fatal(err, code, out.String(), diag.String())
	}
	if r.Results[0].OK || !strings.Contains(r.Results[0].Error, "deadline") || !r.Results[1].OK || r.Results[1].Models[0].ID != "later" || r.Results[2].OK || r.Results[2].Error == "" {
		t.Fatal(r)
	}
}
