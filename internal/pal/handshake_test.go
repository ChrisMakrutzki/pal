package pal

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ChrisMakrutzki/pal/internal/review"
)

// quick shortens the handshake's timings for a test.
func quick(t *testing.T) {
	t.Helper()
	s, l, p := startLimit, lateResult, pollEvery
	startLimit, lateResult, pollEvery = 500*time.Millisecond, 100*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { startLimit, lateResult, pollEvery = s, l, p })
}

// left is the files left in dir.
func left(t *testing.T, dir string) []string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestHandshakeResult(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	w, err := startWaiting(dir)
	if err != nil {
		t.Fatal(err)
	}
	v, err := claim(w.file)
	if err != nil || !v.waited || v.abandoned() {
		t.Fatalf("claim: %+v %v", v, err)
	}
	want := review.Result{Verdict: review.Changes, Comments: []review.Comment{{ID: "c1", Path: "a.go", Line: 3, Text: "why"}}}
	go func() {
		time.Sleep(50 * time.Millisecond)
		v.end(want, nil)
	}()
	got, err := w.await(0)
	if err != nil || got.Verdict != review.Changes || len(got.Comments) != 1 || got.Comments[0].Text != "why" {
		t.Fatalf("await: %+v %v", got, err)
	}
	if l := left(t, dir); len(l) != 0 {
		t.Errorf("files left: %v", l)
	}
}

func TestHandshakeViewerFails(t *testing.T) {
	quick(t)
	w, _ := startWaiting(t.TempDir())
	v, _ := claim(w.file)
	v.end(review.Result{}, errors.New(`"nope" is no commit`))
	if _, err := w.await(0); err == nil || !strings.Contains(err.Error(), `"nope" is no commit`) {
		t.Errorf("await: %v", err)
	}
}

// A viewer whose pane was closed ends without a result: closed, at once, not after a timeout.
func TestHandshakeViewerGone(t *testing.T) {
	quick(t)
	w, _ := startWaiting(t.TempDir())
	v, _ := claim(w.file)
	v.lock.Close()
	start := time.Now()
	if res, err := w.await(0); err != nil || res.Verdict != review.Closed {
		t.Errorf("await: %+v %v", res, err)
	}
	if time.Since(start) > time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

// A pid file naming a live process (here this one: a pid reused) but held by nobody is a viewer that ended.
func TestHandshakePidReuse(t *testing.T) {
	quick(t)
	w, _ := startWaiting(t.TempDir())
	os.WriteFile(w.file+".pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
	done := make(chan error, 1)
	go func() {
		res, err := w.await(0)
		if err == nil && res.Verdict != review.Closed {
			err = errors.New("verdict " + res.Verdict)
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("still waiting on a reused pid")
	}
}

func TestHandshakeNotStarted(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	w, _ := startWaiting(dir)
	if _, err := w.await(0); err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Errorf("await: %v", err)
	}
	if l := left(t, dir); len(l) != 0 {
		t.Errorf("files left: %v", l)
	}
}

// After a timeout the viewer learns nobody waits; when it ends it leaves nothing behind.
func TestHandshakeTimeout(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	w, _ := startWaiting(dir)
	v, _ := claim(w.file)
	if _, err := w.await(50 * time.Millisecond); err == nil || !strings.Contains(err.Error(), "no verdict") {
		t.Fatalf("await: %v", err)
	}
	if !v.abandoned() {
		t.Fatal("the viewer does not see the waiter gone")
	}
	v.end(review.Result{Verdict: review.Approved}, nil)
	if l := left(t, dir); len(l) != 0 {
		t.Errorf("files left: %v", l)
	}
}

func TestHandshakeSignal(t *testing.T) {
	quick(t)
	w, _ := startWaiting(t.TempDir())
	v, _ := claim(w.file)
	go func() {
		time.Sleep(100 * time.Millisecond)
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	if _, err := w.await(0); err == nil || !strings.Contains(err.Error(), "stopped waiting") {
		t.Fatalf("await: %v", err)
	}
	if !v.abandoned() {
		t.Error("the viewer does not see the waiter gone")
	}
}

// A viewer started by hand with --result, nobody waiting, is never told it was abandoned.
func TestViewerWithoutWaiter(t *testing.T) {
	file := filepath.Join(t.TempDir(), "r.json")
	v, err := claim(file)
	if err != nil || v.waited || v.abandoned() {
		t.Fatalf("claim: %+v %v", v, err)
	}
	v.end(review.Result{Verdict: review.Approved}, nil)
	if r, ok := readResult(file); !ok || r.Verdict != review.Approved {
		t.Errorf("result: %+v", r)
	}
}

func TestSweep(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-2 * staleAfter)
	for _, name := range []string{"1.json", "1.json.pid", "1.json.wait", "2.json.pid", "3.json"} {
		path := filepath.Join(dir, name)
		os.WriteFile(path, nil, 0o644)
		os.Chtimes(path, old, old)
	}
	w, _ := startWaiting(dir) // sweeps, and is itself fresh
	lock, _ := lockNew(filepath.Join(dir, "4.json.wait"), "")
	defer lock.Close()
	os.Chtimes(filepath.Join(dir, "4.json.wait"), old, old)
	sweep(dir)
	got := strings.Join(left(t, dir), " ")
	if got != "4.json.wait "+filepath.Base(w.file)+".wait" && got != filepath.Base(w.file)+".wait 4.json.wait" {
		t.Errorf("left: %s", got)
	}
}

func TestGuard(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "r.json")
	run := func(argv ...string) {
		t.Helper()
		g := guard(file, argv)
		exec.Command(g[0], g[1:]...).Run()
	}
	run("true") // nobody waits: nothing to write
	if _, ok := readResult(file); ok {
		t.Fatal("wrote a result nobody waits for")
	}
	os.WriteFile(file+".wait", nil, 0o644)
	run("sh", "-c", "exit 3")
	if r, ok := readResult(file); !ok || r.Error != "the viewer ended with status 3" {
		t.Fatalf("result: %+v %v", r, ok)
	}
	writeResult(file, resultFile{Result: review.Result{Verdict: review.Approved}})
	run("true")
	if r, _ := readResult(file); r.Verdict != review.Approved || r.Error != "" {
		t.Errorf("the viewer's own result was replaced: %+v", r)
	}
	os.Remove(file)
	run("sh", "-c", "kill -HUP $$")
	if _, ok := readResult(file); ok {
		t.Error("a pane closed (SIGHUP) wrote an error")
	}
	run("true") // ended well, yet wrote no result
	if r, _ := readResult(file); r.Error != "the viewer ended with status 0" {
		t.Errorf("result: %+v", r)
	}
}
