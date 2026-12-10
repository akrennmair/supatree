package reviewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/panamafrancis/supatree/pkg/supatree"
)

func TestRunEnd(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// What claude -p wrote when the agent ended its turn waiting on a
	// background CI poll (rv-ads-service-538, 2026-12-10), shortened.
	bg := write("bg.jsonl", `{"type":"system","subtype":"init"}
{"type":"result","subtype":"success","is_error":false,"result":"Two of the three reviews are posted. The last is waiting on its CI run."}
Background tasks still running 10m after the last turn (shell "for i in $(seq 1 55); do out=$(gh pr checks 741"); stopping them. Set CLAUDE_CODE_PRINT_BG_WAIT_CEILING_MS=0 to wait indefinitely.
{"type":"system","subtype":"task_updated","task_id":"b9kgcydov","patch":{"status":"killed"}}
`)
	// The same without claude's own line: the killed task alone tells.
	killed := write("killed.jsonl", `{"type":"result","subtype":"success","is_error":false}
{"type":"system","subtype":"task_updated","task_id":"x","patch":{"status":"killed"}}
`)
	// A task killed before the turn ended is not one left behind.
	early := write("early.jsonl", `{"type":"system","subtype":"task_updated","task_id":"x","patch":{"status":"killed"}}
{"type":"result","subtype":"success","is_error":false}
`)
	errored := write("err.jsonl", `{"type":"result","subtype":"error_max_turns","is_error":true}
`)
	empty := write("empty.jsonl", "  nono v0.81.0\n")
	for _, c := range []struct {
		name string
		res  supatree.HeadlessResult
		want string
	}{
		{"background task", supatree.HeadlessResult{Log: bg}, "background task was still running"},
		{"killed task", supatree.HeadlessResult{Log: killed}, "background task was still running"},
		{"task killed during the turn", supatree.HeadlessResult{Log: early}, "ended its turn without posting it"},
		{"error result", supatree.HeadlessResult{Log: errored}, "ended in an error (error_max_turns)"},
		{"no result", supatree.HeadlessResult{Log: empty}, "without a result in its log"},
		{"missing log", supatree.HeadlessResult{Log: filepath.Join(dir, "none")}, "without a result in its log"},
		{"timeout", supatree.HeadlessResult{Log: bg, TimedOut: true, ExitCode: -1, Duration: 30 * time.Minute}, "timed out after 30m0s"},
		{"exit status", supatree.HeadlessResult{Log: bg, ExitCode: 2}, "exited with status 2"},
	} {
		if got := runEnd(c.res); !strings.Contains(got, c.want) {
			t.Errorf("%s: runEnd = %q, want %q", c.name, got, c.want)
		}
	}
	// Nothing the agent wrote is copied.
	if got := runEnd(supatree.HeadlessResult{Log: bg}); strings.Contains(got, "CI run") || strings.Contains(got, "gh pr checks") {
		t.Errorf("runEnd copied the agent's words: %q", got)
	}
}

func TestMissingReviews(t *testing.T) {
	res := supatree.HeadlessResult{Log: "/l/reviewer.jsonl"}
	got := missingReviews([]string{"o/ads#538", "o/docs#176"}, []string{"o/api#741"}, "the agent ended its turn", res).Error()
	want := "posted: o/ads#538, o/docs#176; missing: o/api#741 — the agent ended its turn (exit 0, log /l/reviewer.jsonl)"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := missingReviews(nil, []string{"o/api#741"}, "x", res).Error(); strings.Contains(got, "posted") {
		t.Errorf("names posted reviews when there were none: %q", got)
	}
}

func TestBriefRetryAndCI(t *testing.T) {
	b := Brief(bot, true, []briefPR{
		{Alias: apiAlias, URL: "https://github.com/o/api/pull/1", LastRunEnd: "the run timed out after 30m0s"},
		{Alias: webAlias, URL: "https://github.com/o/web/pull/2"},
	}, nil, Guidance{})
	if !strings.Contains(b, "An earlier run ended without a review of it posted: the run timed out after 30m0s.") {
		t.Errorf("brief does not say why the last run failed:\n%s", b)
	}
	if strings.Count(b, "An earlier run") != 1 {
		t.Errorf("retry note on a pull request with no failed run:\n%s", b)
	}
	if !strings.Contains(b, "Never leave a review unposted to wait for checks") || !strings.Contains(b, "Do not wait in a background task") {
		t.Errorf("brief lacks the checks rule:\n%s", b)
	}
}
