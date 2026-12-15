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
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"idle"}}, "a", false, false, time.Minute); err != nil || st != "idle" || ny {
		t.Errorf("idle: %q %v %v", st, ny, err)
	}
	// just sent to: the idle before the turn starts doesn't count
	f := &fakeAgent{statuses: []string{"idle", "working", "working", "done"}}
	if st, _, err := WaitAgent(f, "a", true, false, time.Minute); err != nil || st != "done" || f.n != 4 {
		t.Errorf("after send: %q %v after %d", st, err, f.n)
	}
	// a turn that outlasts the timeout
	if _, _, err := WaitAgent(&fakeAgent{statuses: []string{"working"}}, "a", false, false, time.Second); err == nil || !strings.Contains(err.Error(), "still working") {
		t.Errorf("timeout: %v", err)
	}
	// a turn that starts and ends idle again
	f = &fakeAgent{statuses: []string{"idle", "working", "working", "idle"}}
	if st, _, err := WaitAgent(f, "a", true, false, time.Minute); err != nil || st != "idle" || f.n != 4 {
		t.Errorf("after start, back to idle: %q %v after %d", st, err, f.n)
	}
	// straight to a prompt: back at once, without the start window
	start := time.Now()
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"idle", "blocked"}}, "a", true, false, time.Minute); err != nil || st != "blocked" || !ny || time.Since(start) > 5*time.Second {
		t.Errorf("after start, blocked: %q %v %v after %s", st, ny, err, time.Since(start))
	}
	// a prompt mid-turn ends a plain wait too
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"working", "blocked"}}, "a", false, false, time.Minute); err != nil || st != "blocked" || !ny {
		t.Errorf("blocked: %q %v %v", st, ny, err)
	}
	// a turn that ran between two reads
	if st, _, err := WaitAgent(&fakeAgent{statuses: []string{"idle", "done"}}, "a", true, false, time.Minute); err != nil || st != "done" {
		t.Errorf("after start, changed: %q %v", st, err)
	}
	// no turn starts: an error, not done
	if st, _, err := WaitAgent(&fakeAgent{statuses: []string{"idle"}}, "a", true, false, 2*time.Second); err == nil || !strings.Contains(err.Error(), "did not start a turn") || st != "idle" {
		t.Errorf("no turn: %q %v", st, err)
	}

	// through prompts: blocked is waited through, and reported
	f = &fakeAgent{statuses: []string{"working", "blocked", "blocked", "working", "done"}}
	if st, ny, err := WaitAgent(f, "a", false, true, time.Minute); err != nil || st != "done" || !ny || f.n != 5 {
		t.Errorf("through prompts: %q %v %v after %d", st, ny, err, f.n)
	}
	// through prompts after start: the blocked read starts the turn, then is waited through
	f = &fakeAgent{statuses: []string{"idle", "blocked", "working", "idle"}}
	if st, ny, err := WaitAgent(f, "a", true, true, time.Minute); err != nil || st != "idle" || !ny || f.n != 4 {
		t.Errorf("through prompts after start: %q %v %v after %d", st, ny, err, f.n)
	}
	// through prompts, never blocked
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"working", "done"}}, "a", false, true, time.Minute); err != nil || st != "done" || ny {
		t.Errorf("through prompts, not blocked: %q %v %v", st, ny, err)
	}
	// through prompts, blocked until the timeout
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"blocked"}}, "a", false, true, 2*time.Second); err == nil || !strings.Contains(err.Error(), "still blocked") || st != "blocked" || !ny {
		t.Errorf("through prompts, timeout: %q %v %v", st, ny, err)
	}

	// shell (background shells or monitors still running) is waited through like working
	f = &fakeAgent{statuses: []string{"working", "shell", "working", "idle"}}
	if st, _, err := WaitAgent(f, "a", false, false, time.Minute); err != nil || st != "idle" || f.n != 4 {
		t.Errorf("shell: %q %v after %d", st, err, f.n)
	}
	// shell starts the turn after a send, and is waited through
	f = &fakeAgent{statuses: []string{"idle", "shell", "shell", "idle"}}
	if st, _, err := WaitAgent(f, "a", true, false, time.Minute); err != nil || st != "idle" {
		t.Errorf("after start, shell: %q %v after %d", st, err, f.n)
	}
	// a prompt after shell still ends a plain wait
	if st, ny, err := WaitAgent(&fakeAgent{statuses: []string{"shell", "blocked"}}, "a", false, false, time.Minute); err != nil || st != "blocked" || !ny {
		t.Errorf("shell, blocked: %q %v %v", st, ny, err)
	}
	// shell until the timeout
	if _, _, err := WaitAgent(&fakeAgent{statuses: []string{"shell"}}, "a", false, false, time.Second); err == nil || !strings.Contains(err.Error(), "still shell") {
		t.Errorf("shell, timeout: %v", err)
	}
	// through prompts: shell and blocked both waited through
	f = &fakeAgent{statuses: []string{"working", "shell", "blocked", "shell", "done"}}
	if st, ny, err := WaitAgent(f, "a", false, true, time.Minute); err != nil || st != "done" || !ny {
		t.Errorf("through prompts, shell: %q %v %v after %d", st, ny, err, f.n)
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

	// claude up without its session record yet: not ready, unlike an agent whose status can't be told
	starting := errors.New("claude in b1 is starting")
	f = &fakeAgent{statuses: []string{"", "", "idle", "working"}, errs: []error{starting, starting}}
	if st, err := SubmitTask(f, "claude", "b1", "do it", time.Second); err != nil || st != "working" ||
		len(f.sent) != 1 || f.sentAt[0] != 3 {
		t.Errorf("starting: %q %v, sent %q after %v", st, err, f.sent, f.sentAt)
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

// idAgents reports, per id, the statuses in turn, then the last one forever; an id in errs fails.
type idAgents struct {
	statuses map[string][]string
	errs     map[string]error
	n        map[string]int
}

func (f *idAgents) Send(id, text string) error                { return nil }
func (f *idAgents) Read(id string, lines int) (string, error) { return "", nil }
func (f *idAgents) Status(id string) (string, error) {
	if err := f.errs[id]; err != nil {
		return "", err
	}
	if f.n == nil {
		f.n = map[string]int{}
	}
	s := f.statuses[id]
	i := min(f.n[id], len(s)-1)
	f.n[id]++
	return s[i], nil
}

func TestWaitAgents(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses map[string][]string
		errs     map[string]error
		timeout  time.Duration
		id, st   string
		err      string
	}{
		{name: "one idle at once", statuses: map[string][]string{"a": {"working"}, "b": {"idle"}}, id: "b", st: "idle"},
		{name: "b finishes", statuses: map[string][]string{"a": {"working"}, "b": {"working", "done"}}, id: "b", st: "done"},
		{name: "same round: first in order", statuses: map[string][]string{"a": {"working", "blocked"}, "b": {"working", "done"}}, id: "a", st: "blocked"},
		{name: "timeout", statuses: map[string][]string{"a": {"working"}, "b": {"working"}}, timeout: time.Second, err: "none of a, b stopped working"},
		{name: "shell is still working", statuses: map[string][]string{"a": {"working", "shell", "working", "idle"}, "b": {"working"}}, id: "a", st: "idle"},
		{name: "shell until the timeout", statuses: map[string][]string{"a": {"shell"}, "b": {"shell"}}, timeout: time.Second, err: "none of a, b stopped working"},
		{name: "status error", statuses: map[string][]string{"a": {"working"}}, errs: map[string]error{"b": errors.New("no such terminal")}, err: "b: no such terminal"},
	} {
		timeout := tc.timeout
		if timeout == 0 {
			timeout = time.Minute
		}
		id, st, err := WaitAgents(&idAgents{statuses: tc.statuses, errs: tc.errs}, []string{"a", "b"}, timeout)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: err %v, want %q", tc.name, err, tc.err)
			}
			continue
		}
		if err != nil || id != tc.id || st != tc.st {
			t.Errorf("%s: %q %q %v, want %q %q", tc.name, id, st, err, tc.id, tc.st)
		}
	}
}
