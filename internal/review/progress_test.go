package review

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgressWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log strings.Builder
		finished := make(chan string)
		go waitForAgents(&log, "review-plan", []string{"codex", "agy"}, finished)
		finished <- "agy"
		time.Sleep(61 * time.Second)
		synctest.Wait()
		if !strings.Contains(log.String(), "1/2 done | running codex | 30s elapsed") ||
			!strings.Contains(log.String(), "1/2 done | running codex | 1m0s elapsed") {
			t.Fatal(log.String())
		}
		finished <- "codex"
		synctest.Wait()
		if !strings.Contains(log.String(), "2/2 done | finished codex") {
			t.Fatal(log.String())
		}
	})
}
