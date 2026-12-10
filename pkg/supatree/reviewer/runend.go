package reviewer

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/panamafrancis/supatree/pkg/supatree"
)

// runEnd says why a headless run ended, from its result and its log, for a
// person reading `reviewer status` and for the next run's brief. Every word
// of it is supatree's own: nothing the agent wrote is copied, since what it
// wrote may come from a pull request.
func runEnd(res supatree.HeadlessResult) string {
	switch {
	case res.TimedOut:
		return fmt.Sprintf("the run timed out after %s", res.Duration.Round(time.Second))
	case res.ExitCode != 0:
		return fmt.Sprintf("the agent exited with status %d", res.ExitCode)
	}
	l := readRunLog(res.Log)
	switch {
	case l.bgStopped:
		return "the agent ended its turn while a background task was still running, and the task was stopped: nothing came back to it"
	case l.result && l.isError:
		return fmt.Sprintf("the agent's turn ended in an error (%s)", orUnknown(l.subtype))
	case l.result:
		return "the agent ended its turn without posting it"
	default:
		return "the run ended without a result in its log"
	}
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// runLog is what runEnd needs from a stream-json log.
type runLog struct {
	result    bool   // a result event: the agent's turn ended
	isError   bool   // the last result event's is_error
	subtype   string // the last result event's subtype
	bgStopped bool   // a background task was stopped after the turn ended
}

// readRunLog reads a headless run's log. A log that is missing or cannot be
// read to the end yields what was read of it.
func readRunLog(path string) runLog {
	var l runLog
	f, err := os.Open(path)
	if err != nil {
		return l
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := sc.Bytes()
		// claude -p's own line, outside the JSON, when it stops what the
		// agent left running after its last turn.
		if bytes.HasPrefix(line, []byte("Background tasks still running")) {
			l.bgStopped = true
			continue
		}
		if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
			continue
		}
		var ev struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			IsError bool   `json:"is_error"`
			Patch   struct {
				Status string `json:"status"`
			} `json:"patch"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch {
		case ev.Type == "result":
			l.result, l.isError, l.subtype = true, ev.IsError, ev.Subtype
		case ev.Type == "system" && ev.Subtype == "task_updated" && ev.Patch.Status == "killed" && l.result:
			l.bgStopped = true
		}
	}
	_ = sc.Err()
	return l
}

// missingReviews is the reason recorded on each pull request a run left
// without a review: which of the run's pull requests got one and which did
// not, and why the run ended.
func missingReviews(posted, missing []string, end string, res supatree.HeadlessResult) error {
	var b strings.Builder
	if len(posted) > 0 {
		fmt.Fprintf(&b, "posted: %s; ", strings.Join(posted, ", "))
	}
	fmt.Fprintf(&b, "missing: %s — %s (exit %d, log %s)", strings.Join(missing, ", "), end, res.ExitCode, res.Log)
	return errors.New(b.String())
}
