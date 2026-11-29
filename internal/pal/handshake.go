package pal

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/internal/review"
)

// The handshake between a pal that waits for a review (--wait) and the viewer's pal (--here --result <file>), in
// files beside <file>:
//
//	<file>.wait  made and locked by the waiter before it opens the viewer: while it is locked, someone waits
//	<file>.pid   locked by the viewer while it runs (its pid inside, for a person who looks): unlocked, it has ended
//	<file>       the result, written as the viewer ends: the verdict and comments, or the error it failed with
//
// Locks, not pids, say who is still there: the system drops a lock with its process however that ends, and a pid
// can be reused by another process.

// resultFile is what <file> holds.
type resultFile struct {
	review.Result
	Error string `json:"error,omitempty"`
}

// Timings of the handshake; tests shorten them.
var (
	startLimit = 20 * time.Second       // how long a viewer may take to start
	lateResult = time.Second            // how long a result may come after the viewer ended (the guard writes it)
	staleAfter = time.Minute            // how old an unlocked review's files must be before a sweep removes them
	pollEvery  = 200 * time.Millisecond // how often the waiter looks
)

// reviewsDir is where waiting pals put their result files.
func reviewsDir() string { return core.StatePath("pal", "reviews") }

// locked reports whether some process holds the lock on path; false when there is no such file.
func locked(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false
	}
	return errors.Is(err, syscall.EWOULDBLOCK)
}

// lockNew makes path, locked by this process, with text in it. It is made under another name and moved into place
// once locked, so nobody sees it unlocked while its maker lives. The lock lasts as long as the returned file is open.
func lockNew(path, text string) (*os.File, error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	return f, nil
}

// removeReview removes the files of the review whose result goes to file.
func removeReview(file string) {
	for _, suffix := range []string{"", ".tmp", ".pid", ".pid.tmp", ".wait", ".wait.tmp"} {
		os.Remove(file + suffix)
	}
}

// sweep removes the files of reviews in dir that nobody waits for and no viewer shows, once they are stale: left
// by a waiter that was killed, or a viewer that ended after its waiter gave up.
func sweep(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	newest := map[string]time.Time{}
	for _, e := range entries {
		base := e.Name()
		for _, suffix := range []string{".tmp", ".pid", ".wait"} {
			base = strings.TrimSuffix(base, suffix)
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(newest[base]) {
			newest[base] = info.ModTime()
		}
	}
	for base, mod := range newest {
		file := filepath.Join(dir, base)
		if time.Since(mod) > staleAfter && !locked(file+".wait") && !locked(file+".pid") {
			removeReview(file)
		}
	}
}

// waiting is a waiter's side of the handshake.
type waiting struct {
	file string
	lock *os.File // on file.wait
}

// startWaiting clears stale reviews out of dir and claims a new result file there.
func startWaiting(dir string) (*waiting, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	sweep(dir)
	file := filepath.Join(dir, fmt.Sprintf("%d-%d.json", os.Getpid(), time.Now().UnixNano()))
	lock, err := lockNew(file+".wait", strconv.Itoa(os.Getpid()))
	if err != nil {
		return nil, err
	}
	return &waiting{file: file, lock: lock}, nil
}

// stop gives up waiting: the viewer, if it still shows, sees nobody waits any more and cleans up after itself.
func (w *waiting) stop() {
	w.lock.Close()
	os.Remove(w.file + ".wait")
	if !locked(w.file + ".pid") {
		removeReview(w.file)
	}
}

// readResult is the result in file, and whether there is one.
func readResult(file string) (resultFile, bool) {
	var r resultFile
	b, err := os.ReadFile(file)
	if err != nil {
		return r, false
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return resultFile{Error: "the viewer's result is unreadable: " + err.Error()}, true
	}
	return r, true
}

// await waits for the viewer's result: its verdict, or the error it ended with. A viewer that never starts is an
// error; one that ends without a result (its pane was closed) counts as closed without a verdict. A timeout, or
// SIGINT or SIGTERM to this process, gives up waiting.
func (w *waiting) await(timeout time.Duration) (review.Result, error) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	start := time.Now()
	var ended time.Time // when the viewer was first seen gone
	done := func(r resultFile) (review.Result, error) {
		w.lock.Close()
		removeReview(w.file)
		if r.Error != "" {
			return review.Result{}, fmt.Errorf("the viewer failed: %s", r.Error)
		}
		return r.Result, nil
	}
	for {
		if r, ok := readResult(w.file); ok {
			return done(r)
		}
		_, err := os.Stat(w.file + ".pid")
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if time.Since(start) > startLimit {
				w.stop()
				return review.Result{}, fmt.Errorf("the viewer did not start")
			}
		case !locked(w.file + ".pid"):
			if ended.IsZero() {
				ended = time.Now()
			} else if time.Since(ended) > lateResult {
				return done(resultFile{Result: review.Result{Verdict: review.Closed}})
			}
		}
		if timeout > 0 && time.Since(start) > timeout {
			w.stop()
			return review.Result{}, fmt.Errorf("no verdict after %s: the viewer stays open, saying nobody waits any more", timeout)
		}
		select {
		case s := <-sig:
			w.stop()
			return review.Result{}, fmt.Errorf("stopped waiting (%s): the viewer stays open, saying nobody waits any more", s)
		case <-time.After(pollEvery):
		}
	}
}

// viewing is the viewer's side of the handshake.
type viewing struct {
	file   string
	lock   *os.File // on file.pid
	waited bool     // a waiter was there when the viewer started
}

// claim marks the viewer of file as running, until this process ends.
func claim(file string) (*viewing, error) {
	lock, err := lockNew(file+".pid", strconv.Itoa(os.Getpid()))
	if err != nil {
		return nil, fmt.Errorf("can't mark the review as shown: %v", err)
	}
	_, err = os.Stat(file + ".wait")
	return &viewing{file: file, lock: lock, waited: err == nil}, nil
}

// abandoned reports whether the waiter that was there has given up or gone.
func (v *viewing) abandoned() bool { return v.waited && !locked(v.file+".wait") }

// end writes the result, or the error the viewer failed with; when nobody waits any more, it removes the review's
// files instead, as nobody would read them.
func (v *viewing) end(res review.Result, failed error) error {
	defer v.lock.Close()
	if v.abandoned() {
		removeReview(v.file)
		return nil
	}
	r := resultFile{Result: res}
	if failed != nil {
		r.Error = failed.Error()
	}
	return writeResult(v.file, r)
}

func writeResult(file string, r resultFile) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".tmp", b, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

// guard wraps the viewer's argv in a shell that writes an error result when the viewer ends without one (it
// crashed, or failed before it could claim the file), so the waiter hears of it at once. A pane closed by the
// person ends the shell too (SIGHUP, status 129), which leaves no result: closed.
func guard(file string, argv []string) []string {
	script := `f=$1; shift; "$@"; s=$?
[ -e "$f" ] || [ ! -e "$f.wait" ] || [ "$s" = 129 ] || { printf '{"error":"the viewer ended with status %d"}\n' "$s" >"$f.tmp" && mv "$f.tmp" "$f"; }`
	return append([]string{"/bin/sh", "-c", script, "sh", file}, argv...)
}
