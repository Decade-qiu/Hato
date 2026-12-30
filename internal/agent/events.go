package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// The native clients own their transcripts. Retain the ID separately from the
// final answer so users can find the session after the checkout is removed.
func (r *Result) readOutput(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil
	}
	// Some CLI wrappers still emit only the final text.
	if r.Agent != "agy" && data[0] != '{' {
		r.Review = string(data)
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	switch r.Agent {
	case "codex":
		return r.codexOutput(dec)
	case "agy":
		return r.agyOutput(dec)
	default:
		var res struct {
			Session string `json:"session_id"`
			Result  string
			IsError bool `json:"is_error"`
			Subtype string
			Denied  []struct {
				Tool string `json:"tool_name"`
			} `json:"permission_denials"`
		}
		if err := dec.Decode(&res); err != nil {
			return fmt.Errorf("reading Claude result: %w", err)
		}
		r.SessionID = res.Session
		if res.IsError || strings.HasPrefix(res.Subtype, "error") {
			return fmt.Errorf("claude %s: %s", res.Subtype, res.Result)
		}
		if len(res.Denied) > 0 {
			r.denied = true
			r.Warning = fmt.Sprintf("claude denied %d tool action(s), including %q", len(res.Denied), res.Denied[0].Tool)
		}
		r.Review = res.Result
		return nil
	}
}

func (r *Result) codexOutput(dec *json.Decoder) error {
	for {
		var event struct {
			Type   string
			Thread string `json:"thread_id"`
			Item   struct{ Type, Text string }
			Error  struct{ Message string }
		}
		if err := dec.Decode(&event); err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("codex returned no completed turn")
			}
			return fmt.Errorf("reading Codex events: %w", err)
		}
		switch event.Type {
		case "thread.started":
			r.SessionID = event.Thread
		case "item.completed":
			if event.Item.Type == "agent_message" {
				r.Review = event.Item.Text
			}
		case "turn.completed":
			return nil
		case "turn.failed":
			return fmt.Errorf("codex turn failed: %s", event.Error.Message)
		}
	}
}

func (r *Result) agyOutput(dec *json.Decoder) error {
	for {
		var event struct {
			Event   string
			Session string `json:"conversation_id"`
			Result  struct {
				Session                 string `json:"conversation_id"`
				Status, Response, Error string
				Denied                  []struct{ Action string } `json:"denied_actions"`
			}
		}
		if err := dec.Decode(&event); err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("agy returned no result")
			}
			return fmt.Errorf("reading agy events: %w", err)
		}
		if event.Session != "" {
			r.SessionID = event.Session
		}
		if event.Event == "result" {
			res := event.Result
			if res.Session != "" {
				r.SessionID = res.Session
			}
			if res.Status != "SUCCESS" {
				return fmt.Errorf("agy %s: %s", res.Status, res.Error)
			}
			if len(res.Denied) > 0 {
				r.denied = true
				r.Warning = fmt.Sprintf("agy denied %d tool action(s), including %q", len(res.Denied), res.Denied[0].Action)
			}
			r.Review = res.Response
			return nil
		}
	}
}
