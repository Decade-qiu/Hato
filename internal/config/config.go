package config

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

func AgentName(name string) string {
	switch name {
	case "codex", "codex-cli":
		return "codex"
	case "claude", "claude-code":
		return "claude"
	case "agy", "agy-cli":
		return "agy"
	}
	return ""
}

type Selection struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func (s Selection) Valid() bool {
	return (s.Model == "" || ValidChoice(s.Model)) && (s.Effort == "" || ValidChoice(s.Effort))
}

type VerifyLimits struct {
	Soft int `json:"soft"`
	Hard int `json:"hard"`
}

func (l VerifyLimits) Validate() error {
	if l.Soft < 1 || l.Hard < l.Soft {
		return errors.New("verify_limits requires 1 <= soft <= hard")
	}
	return nil
}

type Instructions struct {
	Review string `json:"review"`
	Verify string `json:"verify"`
}

type Config struct {
	Agents       []string             `json:"agents"`
	JSON         bool                 `json:"json"`
	Timeout      string               `json:"timeout"`
	NoSave       bool                 `json:"no_save"`
	Instructions Instructions         `json:"instructions"`
	VerifyLimits VerifyLimits         `json:"verify_limits"`
	Providers    map[string]Selection `json:"providers"`
}

func Load(path string) (Config, error) {
	c := Config{VerifyLimits: VerifyLimits{Soft: 2, Hard: 3}}
	if path == "" {
		path = os.Getenv("HATO_CONFIG")
	}
	optional := path == ""
	if optional {
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) {
			home, err := os.UserHomeDir()
			if err != nil {
				return c, err
			}
			base = filepath.Join(home, ".config")
		}
		path = filepath.Join(base, "hato", "config.json")
	}
	file, err := os.Open(path)
	if optional && os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, fmt.Errorf("config: %w", err)
	}
	defer file.Close()
	dec := json.NewDecoder(file)
	dec.DisallowUnknownFields()
	parsed := &c
	if err := dec.Decode(&parsed); err != nil {
		return c, fmt.Errorf("config %s: %w", path, err)
	}
	if parsed == nil || dec.Decode(new(any)) != io.EOF {
		return c, fmt.Errorf("config %s: expected one JSON object", path)
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("config %s: %w", path, err)
	}
	return c, nil
}

func (c *Config) validate() error {
	if err := c.VerifyLimits.Validate(); err != nil {
		return err
	}
	for i, name := range c.Agents {
		agent := AgentName(name)
		if agent == "" || slices.Contains(c.Agents[:i], agent) {
			return fmt.Errorf("unknown or duplicate agent %q", name)
		}
		c.Agents[i] = agent
	}
	if c.Timeout != "" {
		if d, err := time.ParseDuration(c.Timeout); err != nil || d <= 0 {
			return errors.New("timeout must be a positive duration such as 20m")
		}
	}
	for agent, s := range c.Providers {
		if agent == "" || AgentName(agent) != agent {
			return fmt.Errorf("unknown provider %q, use codex, agy or claude", agent)
		}
		if !s.Valid() {
			return fmt.Errorf("invalid model or effort for %s", agent)
		}
	}
	return nil
}

// Pass native IDs through unchanged, including aliases, [1m] and provider
// prefixes. A live catalog lookup is only needed for "model list".
func ValidChoice(value string) bool {
	return value != "" && !strings.HasPrefix(value, "-") &&
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

var ErrSelection = errors.New("invalid model selection")

// An empty key denotes an unqualified flag. Scoped flags take precedence
// over shared flags regardless of argument order.
type Overrides map[string]string

func (m Overrides) Add(flag, value string) error {
	var agent string
	if name, v, scoped := strings.Cut(value, "="); scoped {
		agent = AgentName(name)
		if agent == "" {
			return fmt.Errorf("unknown agent %q", name)
		}
		value = v
	}
	if !ValidChoice(value) && !(flag == "effort" && value == "-") {
		return errors.New("expected VALUE or AGENT=VALUE")
	}
	if _, exists := m[agent]; exists {
		return errors.New("duplicate selection for the same target")
	}
	m[agent] = value
	return nil
}

func SelectModels(agents []string, defaults map[string]Selection, models, efforts Overrides) (map[string]Selection, error) {
	if len(agents) != 1 && models[""] != "" {
		return nil, errors.New("use --model AGENT=ID when selecting multiple agents")
	}
	for _, flags := range []Overrides{models, efforts} {
		for agent := range flags {
			if agent != "" && !slices.Contains(agents, agent) {
				return nil, fmt.Errorf("model or effort targets unselected agent %q", agent)
			}
		}
	}
	selected := make(map[string]Selection)
	for _, agent := range agents {
		s := defaults[agent]
		s.Model = cmp.Or(models[agent], models[""], s.Model)
		s.Effort = cmp.Or(efforts[agent], efforts[""], s.Effort)
		if s.Effort == "-" {
			s.Effort = ""
		}
		if !s.Valid() {
			return nil, fmt.Errorf("invalid model or effort for %s", agent)
		}
		selected[agent] = s
	}
	return selected, nil
}
