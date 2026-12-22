package learning

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHarnessFailuresReportReasonAndKeepDetailsPrivate(t *testing.T) {
	for name, test := range map[string]struct{ harness, output, want, detail string }{
		"usage limit":   {"pi", "echo 'Codex error: The usage limit has been reached SECRET' >&2", "usage or rate limit reached", "usage limit has been reached SECRET"},
		"auth":          {"pi", "echo 'Error: 401 Unauthorized SECRET' >&2", "authentication failed", "401 Unauthorized SECRET"},
		"unrecognized":  {"pi", "echo 'flux capacitor SECRET' >&2", "unrecognized harness error", "flux capacitor SECRET"},
		"echoed prompt": {"codex", "printf 'usage limit reached\\n1\\n2\\n3\\nflux capacitor SECRET\\n' >&2", "unrecognized harness error", "flux capacitor SECRET"},
		"long output":   {"pi", "head -c 200000 /dev/zero | tr '\\0' 'x' >&2; printf '\\nusage limit SECRET\\n' >&2", "usage or rate limit reached", "usage limit SECRET"},
		"claude event":  {"claude", `echo '{"type":"result","subtype":"success","is_error":true,"result":"Weekly usage limit SECRET","tokens":401}'`, "usage or rate limit reached", "Weekly usage limit SECRET"},
		"opencode":      {"opencode", `echo '{"type":"error","sessionID":"s","error":{"type":"provider.quota","message":"SECRET"}}'`, "usage or rate limit reached", "SECRET"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := workerFixture(t, test.harness, "automatic")
			script := "#!/bin/sh\ncat >/dev/null\n" + test.output + "\nexit 1\n"
			if err := os.WriteFile(c.Learning.Executable, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := RunOnce(context.Background(), c); err == nil {
				t.Fatal("harness failure was not reported")
			}
			report := LoadFailureStatus(c.Learning.StateDir).Error
			if !strings.Contains(report, test.want) || strings.Contains(report, "SECRET") {
				t.Fatalf("report: %s", report)
			}
			path := filepath.Join(c.Learning.StateDir, "last_harness_error.log")
			saved, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(saved), test.detail) {
				t.Fatalf("saved %q %v", saved, err)
			}
			if info, _ := os.Stat(path); info.Mode().Perm() != 0600 {
				t.Fatalf("log mode %v", info.Mode())
			}
			assertReviewed(t, c, 0)
		})
	}
}
