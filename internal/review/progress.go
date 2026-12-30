package review

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// Only reviewer names cross this channel. Keep all results, including errors
// and verdicts, together until the last reviewer finishes.
func waitForAgents(w io.Writer, command string, agents []string, finished <-chan string) {
	start := time.Now()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	pending := slices.Clone(agents)
	status := func(event string) {
		if len(pending) > 0 {
			event += " | running " + strings.Join(pending, ", ")
		}
		fmt.Fprintf(w, "hato [%s] %d/%d done%s | %s elapsed\n", command,
			len(agents)-len(pending), len(agents), event, time.Since(start).Truncate(time.Second))
	}
	status("")
	for len(pending) > 0 {
		select {
		case name := <-finished:
			i := slices.Index(pending, name)
			pending = slices.Delete(pending, i, i+1)
			status(" | finished " + name)
		case <-ticker.C:
			status("")
		}
	}
}
