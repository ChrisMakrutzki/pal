package host

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// fakeAgent reports the statuses in turn, then the last one forever; errs, when given, are the errors that go with
// them. It records what is sent, and after how many status readings.
type fakeAgent struct {
	statuses []string
	errs     []error
	n        int
	sent     []string
	sentAt   []int
}

func (f *fakeAgent) Send(id, text string) error {
	f.sent, f.sentAt = append(f.sent, text), append(f.sentAt, f.n)
	return nil
}
func (f *fakeAgent) Read(id string, lines int) (string, error) { return "", nil }
func (f *fakeAgent) Status(id string) (string, error) {
	i := min(f.n, len(f.statuses)-1)
	f.n++
	if i < len(f.errs) && f.errs[i] != nil {
		return "", f.errs[i]
	}
	return f.statuses[i], nil
}

func TestWaitAgent(t *testing.T) {
	// idle and not just sent to: done at once
	if st, err := WaitAgent(&fakeAgent{statuses: []string{"idle"}}, "a", false, time.Minute); err != nil || st != "idle" {
		t.Errorf("idle: %q %v", st, err)
	}
	// just sent to: the idle before the turn starts doesn't count
	f := &fakeAgent{statuses: []string{"idle", "working", "working", "done"}}
	if st, err := WaitAgent(f, "a", true, time.Minute); err != nil || st != "done" || f.n != 4 {
		t.Errorf("after send: %q %v after %d", st, err, f.n)
	}
	// a turn that outlasts the timeout
	if _, err := WaitAgent(&fakeAgent{statuses: []string{"working"}}, "a", false, time.Second); err == nil {
		t.Error("timeout: no error")
	}
	// a turn that starts and ends idle again
	f = &fakeAgent{statuses: []string{"idle", "working", "working", "idle"}}
	if st, err := WaitAgent(f, "a", true, time.Minute); err != nil || st != "idle" || f.n != 4 {
		t.Errorf("after start, back to idle: %q %v after %d", st, err, f.n)
	}
	// straight to a prompt: back at once, without the start window
	start := time.Now()
	if st, err := WaitAgent(&fakeAgent{statuses: []string{"idle", "blocked"}}, "a", true, time.Minute); err != nil || st != "blocked" || time.Since(start) > 5*time.Second {
		t.Errorf("after start, blocked: %q %v after %s", st, err, time.Since(start))
	}
	// a prompt mid-turn ends a plain wait too
	if st, err := WaitAgent(&fakeAgent{statuses: []string{"working", "blocked"}}, "a", false, time.Minute); err != nil || st != "blocked" {
		t.Errorf("blocked: %q %v", st, err)
	}
	// a turn that ran between two reads
	if st, err := WaitAgent(&fakeAgent{statuses: []string{"idle", "done"}}, "a", true, time.Minute); err != nil || st != "done" {
		t.Errorf("after start, changed: %q %v", st, err)
	}
	// no turn starts: an error, not done
	if st, err := WaitAgent(&fakeAgent{statuses: []string{"idle"}}, "a", true, 2*time.Second); err == nil || !strings.Contains(err.Error(), "did not start a turn") || st != "idle" {
		t.Errorf("no turn: %q %v", st, err)
	}
}

func TestSubmitTask(t *testing.T) {
	defer func(p, s, c time.Duration) { StatusPoll, ReadySettle, SubmitConfirm = p, s, c }(StatusPoll, ReadySettle, SubmitConfirm)
	StatusPoll, ReadySettle, SubmitConfirm = time.Millisecond, time.Millisecond, 20*time.Millisecond
	notUp := errors.New("no agent runs in b1")

	// not up, then loading, then ready: sent once, after idle, and taken
	f := &fakeAgent{statuses: []string{"", "", "idle", "working"}, errs: []error{notUp}}
	if st, err := SubmitTask(f, "claude", "b1", "do it", time.Second); err != nil || st != "working" ||
		len(f.sent) != 1 || f.sent[0] != "do it" || f.sentAt[0] != 3 {
		t.Errorf("ready: %q %v, sent %q after %v", st, err, f.sent, f.sentAt)
	}

	// never up: nothing sent, the last error said
	f = &fakeAgent{statuses: []string{""}, errs: []error{notUp}}
	if _, err := SubmitTask(f, "claude", "b1", "do it", 20*time.Millisecond); err == nil || len(f.sent) != 0 ||
		!strings.Contains(err.Error(), "claude in b1 did not accept input") || !strings.Contains(err.Error(), "pal agent send b1") {
		t.Errorf("never up: %v, sent %q", err, f.sent)
	}
	f = &fakeAgent{statuses: []string{""}}
	if _, err := SubmitTask(f, "claude", "b1", "do it", 20*time.Millisecond); err == nil || len(f.sent) != 0 {
		t.Errorf("never a status: %v, sent %q", err, f.sent)
	}

	// ready, but the task never starts a turn: an error naming the id, and no resend
	f = &fakeAgent{statuses: []string{"idle"}}
	if _, err := SubmitTask(f, "claude", "b1", "do it", time.Second); err == nil || len(f.sent) != 1 ||
		!strings.Contains(err.Error(), "not submitted to b1 (agent is idle)") {
		t.Errorf("not taken: %v, sent %q", err, f.sent)
	}

	// an agent whose status the app can't tell: sent once, after the settle, unknown
	ReadySettle = 50 * time.Millisecond
	f = &fakeAgent{statuses: []string{""}, errs: []error{fmt.Errorf("codex runs in b1: %w", ErrNoStatus)}}
	start := time.Now()
	if st, err := SubmitTask(f, "codex", "b1", "do it", time.Second); err != nil || st != "unknown" || len(f.sent) != 1 ||
		time.Since(start) < ReadySettle {
		t.Errorf("no status: %q %v, sent %q after %s", st, err, f.sent, time.Since(start))
	}
	ReadySettle = time.Millisecond

	// busy before anything was sent (a hook) is not ready
	f = &fakeAgent{statuses: []string{"working", "working", "idle", "working"}}
	if st, err := SubmitTask(f, "claude", "b1", "do it", time.Second); err != nil || st != "working" || f.sentAt[0] != 3 {
		t.Errorf("busy first: %q %v, sent after %v", st, err, f.sentAt)
	}
}
