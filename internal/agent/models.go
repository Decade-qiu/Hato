package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"hato/internal/config"
	"hato/internal/workspace"
)

type ModelInfo struct {
	ID            string            `json:"id"`
	Efforts       []string          `json:"efforts"`
	DefaultEffort string            `json:"default_effort,omitempty"`
	Variants      map[string]string `json:"variants,omitempty"`
}

type Catalog struct {
	Agent  string      `json:"agent"`
	OK     bool        `json:"ok"`
	Models []ModelInfo `json:"models,omitempty"`
	Error  string      `json:"error,omitempty"`
}

func Discover(ctx context.Context, agents []string, timeout time.Duration) []Catalog {
	results := make([]Catalog, len(agents))
	var wg sync.WaitGroup
	for i, agent := range agents {
		wg.Go(func() {
			models, err := QueryModels(ctx, agent, timeout)
			results[i] = Catalog{Agent: agent, OK: err == nil, Models: models}
			if err != nil {
				results[i].Error = err.Error()
			}
		})
	}
	wg.Wait()
	return results
}

// Query the installed clients without a user turn, a source checkout or any
// review permission flags. Raw catalogs can contain account and tool data.
func QueryModels(ctx context.Context, agent string, timeout time.Duration) ([]ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dir, err := os.MkdirTemp("", "hato-models-")
	if err != nil {
		return nil, err
	}
	defer workspace.Cleanup(dir)
	var cmd *exec.Cmd
	var parse func([]byte) ([]ModelInfo, error)
	switch agent {
	case "codex":
		cmd = exec.CommandContext(ctx, agent, "debug", "models")
		parse = codexModels
	case "agy":
		cmd = exec.CommandContext(ctx, agent, "models")
		parse = agyModels
	case "claude":
		cmd = exec.CommandContext(ctx, agent, "-p", "--input-format", "stream-json", "--output-format", "stream-json",
			"--verbose", "--no-session-persistence", "--strict-mcp-config", "--tools", "")
		cmd.Stdin = strings.NewReader(`{"type":"control_request","request_id":"catalog","request":{"subtype":"initialize"}}` + "\n")
		parse = claudeModels
	}
	cmd.Dir = dir
	cmd.Env, err = workspace.AgentEnv("", dir, dir)
	if err != nil {
		return nil, err
	}
	out := &capture{limit: 32 << 20}
	cmd.Stdout = out
	if err := runCLI(cmd); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("model discovery failed: %w (check CLI version and sign-in)", err)
	}
	if out.truncated {
		return nil, errors.New("model catalog exceeds 32 MiB")
	}
	models, err := parse(out.buf.Bytes())
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, errors.New("no selectable models reported, check CLI version and sign-in")
	}
	for i, m := range models {
		if !config.ValidChoice(m.ID) || slices.ContainsFunc(m.Efforts, func(e string) bool { return !config.ValidChoice(e) }) {
			return nil, errors.New("invalid model ID or effort in CLI response")
		}
		if m.Efforts == nil {
			models[i].Efforts = []string{}
		}
	}
	return models, nil
}

func codexModels(data []byte) ([]ModelInfo, error) {
	var result struct {
		Models []struct {
			Slug, Visibility string
			Default          string                    `json:"default_reasoning_level"`
			Levels           []struct{ Effort string } `json:"supported_reasoning_levels"`
		}
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("reading codex debug models: %w", err)
	}
	var models []ModelInfo
	for _, m := range result.Models {
		if m.Visibility != "" && m.Visibility != "list" {
			continue
		}
		entry := ModelInfo{ID: m.Slug, DefaultEffort: m.Default}
		for _, level := range m.Levels {
			entry.Efforts = append(entry.Efforts, level.Effort)
		}
		models = append(models, entry)
	}
	return models, nil
}

// Claude Code advertises model values (including aliases) and the supported
// levels per value in the Agent SDK initialization response.
func claudeModels(data []byte) ([]ModelInfo, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var event struct {
			Type     string
			Response struct {
				RequestID string `json:"request_id"`
				Subtype   string
				Response  struct {
					Models []struct {
						Value                 string
						SupportedEffortLevels []string
					}
				}
			}
		}
		if err := dec.Decode(&event); err != nil {
			return nil, errors.New("no model catalog in the Claude Code initialization response")
		}
		r := event.Response
		if event.Type != "control_response" || r.RequestID != "catalog" {
			continue
		}
		if r.Subtype != "success" {
			return nil, errors.New("could not initialize Claude Code, check CLI version and sign-in")
		}
		var models []ModelInfo
		for _, m := range r.Response.Models {
			models = append(models, ModelInfo{ID: m.Value, Efforts: m.SupportedEffortLevels})
		}
		return models, nil
	}
}

// agy models emits "base-high<TAB>Display name (High)". Require both the
// label and an agy --effort value, since e.g. Orchestrator (Neon) is a
// separate model. Unknown suffixes stay usable as their exact native IDs.
func agyModels(data []byte) ([]ModelInfo, error) {
	levels := []string{"none", "low", "medium", "high", "xhigh", "max"}
	var models []ModelInfo
	indices := make(map[string]int)
	for line := range strings.SplitSeq(string(data), "\n") {
		id, label, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || !config.ValidChoice(id) || strings.EqualFold(id, "id") {
			continue
		}
		base, level := id, ""
		if i := strings.LastIndexByte(id, '-'); i > 0 && i < len(id)-1 {
			suffix := id[i+1:]
			if slices.Contains(levels, suffix) && strings.HasSuffix(strings.ToLower(label), "("+suffix+")") {
				base, level = id[:i], suffix
			}
		}
		idx, ok := indices[base]
		if !ok {
			idx = len(models)
			indices[base] = idx
			models = append(models, ModelInfo{ID: base, Variants: make(map[string]string)})
		}
		if level != "" {
			models[idx].Variants[level] = id
		}
	}
	for i, m := range models {
		for _, level := range levels {
			if m.Variants[level] != "" {
				models[i].Efforts = append(models[i].Efforts, level)
			}
		}
	}
	return models, nil
}
