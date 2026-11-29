package host

import (
	"testing"
	"time"
)

// fakeAgent reports the statuses in turn, then the last one forever.
type fakeAgent struct {
	statuses []string
	n        int
}

func (f *fakeAgent) Send(id, text string) error                { return nil }
func (f *fakeAgent) Read(id string, lines int) (string, error) { return "", nil }
func (f *fakeAgent) Status(id string) (string, error) {
	s := f.statuses[min(f.n, len(f.statuses)-1)]
	f.n++
	return s, nil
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
}
