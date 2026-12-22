package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/andrewmarous/trailmix/config"
)

const harnessErrorFile = "last_harness_error.log"

var harnessReasons = []struct {
	reason  string
	pattern *regexp.Regexp
}{
	{"usage or rate limit reached", regexp.MustCompile(`(?i)usage.?limit|rate.?limit|quota|\b429\b|credit balance|insufficient.?(balance|credit)`)},
	{"authentication failed", regexp.MustCompile(`(?i)\b40[13]\b|unauthorized|authenticat|not logged in|please log ?in|api.?key|token.{0,20}expired`)},
	{"model is unavailable", regexp.MustCompile(`(?i)model.{0,80}(not supported|not found|does not exist|unavailable)`)},
	{"input is too large for the model", regexp.MustCompile(`(?i)context.?(length|window)|(prompt|input).{0,20}too (long|large)`)},
	{"provider is unavailable", regexp.MustCompile(`(?i)overloaded|\b50[0-4]\b|\b529\b|service unavailable`)},
	{"network error", regexp.MustCompile(`(?i)ENOTFOUND|ECONN|ETIMEDOUT|fetch failed|network|connection|timed out`)},
}

// harnessFailure reports a fixed reason and saves the harness's own output to a
// private file, because that output can contain sensitive content.
func harnessFailure(ctx context.Context, c config.Config, cause error, output string) error {
	reason := "unrecognized harness error"
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = "learning.timeout exceeded"
	} else if ctx.Err() != nil {
		reason = "interrupted"
	} else if known := harnessReason(output); known != "" {
		reason = known
	}
	path := filepath.Join(c.Learning.StateDir, harnessErrorFile)
	body := fmt.Sprintf("%s %s: %v\n\n%s\n", time.Now().UTC().Format(time.RFC3339), c.Learning.Harness, cause, strings.TrimSpace(output))
	details := "details: " + path
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		details = "details not saved: " + err.Error()
	}
	return fmt.Errorf("%s learning invocation failed: %s: %w; %s", c.Learning.Harness, reason, cause, details)
}

// harnessReason reads only the last lines. Earlier output can echo the prompt,
// whose transcripts can mention unrelated errors.
func harnessReason(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-3; i-- {
		for _, known := range harnessReasons {
			if known.pattern.MatchString(lines[i]) {
				return known.reason
			}
		}
	}
	return ""
}

// claudeError returns the message in Claude Code's final event. The rest of the
// event holds counters that can resemble HTTP status codes.
func claudeError(final []byte) string {
	var event struct {
		Result string `json:"result"`
	}
	_ = json.Unmarshal(final, &event)
	return event.Result
}
