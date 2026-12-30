package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"hato/internal/agent"
)

func listModels(ctx context.Context, o options, out, stderr io.Writer) int {
	results := agent.Discover(ctx, o.Agents, o.Timeout)
	code := 0
	for _, c := range results {
		if !c.OK {
			code = 1
		}
	}
	if o.json {
		if err := json.NewEncoder(out).Encode(struct {
			Command string          `json:"command"`
			Results []agent.Catalog `json:"results"`
		}{o.Command, results}); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(table, "AGENT\tMODEL\tEFFORTS")
		for _, c := range results {
			if !c.OK {
				fmt.Fprintf(stderr, "hato [%s] %s\n", c.Agent, c.Error)
			}
			for _, model := range c.Models {
				levels := strings.Join(model.Efforts, ", ")
				if levels == "" {
					levels = "-"
				}
				fmt.Fprintf(table, "%s\t%s\t%s\n", c.Agent, model.ID, levels)
			}
		}
		if err := table.Flush(); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if ctx.Err() != nil {
		return 130
	}
	return code
}
