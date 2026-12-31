package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstructionsCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, nil)
	path := filepath.Join(t.TempDir(), "custom.json")
	for _, tc := range []struct {
		input  string
		review string
		verify string
	}{
		{"", "", ""},
		{`{"instructions":{"review":"Check A & B","verify":"复核核心问题"},"providers":{"codex":{"model":"private"}},"agents":["codex"]}`, "Check A & B", "复核核心问题"},
		{`{"instructions":{"verify":"No remote tests."}}`, "", "No remote tests."},
		{`{"instructions":{"review":"Check A."}}`, "Check A.", ""},
	} {
		args := []string{"instructions", "--json"}
		if tc.input != "" {
			write(t, path, tc.input)
			args = append(args, "--config", path)
		}
		var out, diag bytes.Buffer
		code := Run(t.Context(), args, nil, &out, &diag)
		var got map[string]string
		if code != 0 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &got) != nil || len(got) != 3 || got["command"] != "instructions" || got["review"] != tc.review || got["verify"] != tc.verify {
			t.Fatalf("%v exit %d: %s %s", args, code, out.String(), diag.String())
		}
	}
	if entries, err := os.ReadDir(os.Getenv("HATO_STATE_DIR")); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected state: %v %v", entries, err)
	}
	t.Setenv("HATO_CONFIG", path)
	write(t, path, `{"json":true,"instructions":{"verify":"Only check retries."}}`)
	var out, diag bytes.Buffer
	if code := Run(t.Context(), []string{"instructions", "--json=false"}, nil, &out, &diag); code != 0 || diag.Len() != 0 || !strings.Contains(out.String(), "## Review\n(not configured)") || !strings.Contains(out.String(), "## Verify\nOnly check retries.") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestInstructionsRejectBadInput(t *testing.T) {
	stubs(t, nil)
	for _, args := range [][]string{{"codex"}, {"random"}, {"--prompt", "read"}, {"--session-id", "id"}, {"--plan", "-"}, {"--timeout", "1s"}, {"--model", "foo"}} {
		r := jsonRun(t, 2, "", append([]string{"instructions"}, args...)...)
		if r.Error == "" {
			t.Fatal(args, r)
		}
	}
	path := filepath.Join(t.TempDir(), "custom.json")
	for _, input := range []string{`{"instructions":{"typo":"ignored"}}`, `{"instructions":{"review":123}}`, `{"instructions":false}`, `{"instructions":"unstructured"}`} {
		write(t, path, input)
		if r := jsonRun(t, 2, "", "instructions", "--config", path); r.Error == "" {
			t.Fatal(input, r)
		}
	}
}
