package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// GitRecord is the host's record of a sandboxed linked worktree, written when its space opens (see sandbox.Ensure):
// its main checkout, the worktree and the worktree's git dir in <main>/.git/worktrees. The container can write the
// worktree's .git file and its git dir, not the record, so git that pal runs in the worktree uses the record's
// paths, never what those files say (see Command).
type GitRecord struct {
	Main     string `json:"main"`
	Worktree string `json:"worktree"`
	GitDir   string `json:"gitdir"`
	Name     string `json:"-"` // the container, whose state dir holds the record
}

// GitRecordPath is the record of the sandbox name (a container name), next to its Claude config dir and not mounted.
func GitRecordPath(name string) string { return StatePath("pal", "sandboxes", name, "git.json") }

// WriteGitRecord writes the record of the sandbox name, 0600.
func WriteGitRecord(name string, r GitRecord) error {
	return writeRecord(GitRecordPath(name), r)
}

// writeRecord writes v as JSON to path, 0600: through a new temp file next to it, renamed onto it.
func writeRecord(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*") // new, 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // after the rename: nothing there
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// ReadGitRecord reads the record of the sandbox name; nil when there is none. One that can't be read is an error
// naming the file.
func ReadGitRecord(name string) (*GitRecord, error) {
	return readGitRecord(GitRecordPath(name))
}

func readGitRecord(path string) (*GitRecord, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r GitRecord
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err == nil && (r.Main == "" || r.Worktree == "" || r.GitDir == "") {
		err = errors.New("main, worktree or gitdir missing")
	}
	if err != nil {
		return nil, fmt.Errorf("sandbox record %s can't be read: %v", path, err)
	}
	r.Name = filepath.Base(filepath.Dir(path))
	return &r, nil
}

// CheckoutRecordPath is the host's record of the main checkout that the sandbox name (a container name) was opened
// for, when its space is on the main checkout rather than a linked worktree: next to GitRecordPath, not mounted. It is
// no GitRecord: git in a main checkout isn't pinned, and only claude restart reads it.
func CheckoutRecordPath(name string) string {
	return StatePath("pal", "sandboxes", name, "checkout.json")
}

type checkoutRecord struct {
	Main string `json:"main"`
}

// WriteCheckoutRecord writes the record of the main checkout main for the sandbox name, 0600.
func WriteCheckoutRecord(name, main string) error {
	return writeRecord(CheckoutRecordPath(name), checkoutRecord{Main: main})
}

// ReadCheckoutRecord is the main checkout recorded for the sandbox name; "" when there is no record. One that can't
// be read is an error naming the file.
func ReadCheckoutRecord(name string) (string, error) {
	path := CheckoutRecordPath(name)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	var r checkoutRecord
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err == nil && r.Main == "" {
		err = errors.New("main missing")
	}
	if err != nil {
		return "", fmt.Errorf("sandbox record %s can't be read: %v", path, err)
	}
	return r.Main, nil
}

// gitRecords are the records of all sandboxes; one that can't be read is an error. They are read anew on every
// call, never cached: a record written a moment ago counts.
func gitRecords() ([]GitRecord, error) {
	files, err := filepath.Glob(GitRecordPath("*"))
	if err != nil {
		return nil, err
	}
	var out []GitRecord
	for _, f := range files {
		r, err := readGitRecord(f)
		if err != nil {
			return nil, err
		}
		if r != nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

// RecordFor is the record of the sandboxed worktree that dir is or lies in ("": the current directory), nil when
// dir is in none.
func RecordFor(dir string) (*GitRecord, error) {
	rs, err := gitRecords()
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			return nil, err
		}
	}
	for _, r := range rs {
		if Within(dir, r.Worktree) {
			return &r, nil
		}
	}
	return nil, nil
}

// Within reports whether path is dir or lies under it: by their cleaned absolute paths, or by file identity (so a
// path through a symlink, or in another case, still counts).
func Within(path, dir string) bool {
	path, _ = filepath.Abs(path)
	dir, _ = filepath.Abs(dir)
	if path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/") {
		return true
	}
	d, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for p := path; ; p = filepath.Dir(p) {
		if fi, err := os.Stat(p); err == nil && os.SameFile(fi, d) {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

// sameDir reports whether a and b are the same directory: by cleaned path, or by file identity.
func sameDir(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// Command is the command name args… to run in dir, and done, to call once it has run. In a sandboxed worktree (one
// with a record) it is pinned: git (and the git that gh runs) gets GIT_DIR, GIT_COMMON_DIR and GIT_WORK_TREE from the
// record, whatever the worktree's .git file or git dir say, and git fetch and pull get --no-recurse-submodules. The
// worktree's index, which its container can swap at any time, is read once into a private copy that git then uses
// (GIT_INDEX_FILE), unsplit and never split again: what is checked is what git reads. done writes a copy git changed back (see index) and removes it.
// It is refused when that can't be made safe: the record can't be read, its git dirs are no real directories, the
// main checkout's config turns on extensions.worktreeConfig, the index holds a submodule (git would run git in it,
// unpinned, under config the container wrote), or name is wt (which ignores the pinned environment). Anywhere else it
// is exec.Command run in dir, as it always was, and done does nothing.
func Command(dir, name string, args ...string) (cmd *exec.Cmd, done func() error, err error) {
	r, err := RecordFor(dir)
	if err != nil {
		return nil, nil, err
	}
	if r == nil {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		return cmd, func() error { return nil }, nil
	}
	if name == "wt" {
		return nil, nil, fmt.Errorf("wt refused in %s: it is a sandboxed worktree, and wt follows git files its container can change", ShortPath(r.Worktree))
	}
	if err := checkGitDirs(*r); err != nil {
		return nil, nil, err
	}
	if err := CheckWorktreeConfig(r.Main); err != nil {
		return nil, nil, err
	}
	ix, err := snapshotIndex(*r)
	if err != nil {
		return nil, nil, err
	}
	if sub, err := submodule(*r, ix.copy); err != nil || sub != "" {
		if err == nil {
			err = fmt.Errorf("git refused in sandboxed worktree %s: %s holds submodule %s, and git would run git in it unpinned, under config its container can write",
				ShortPath(r.Worktree), ix.path, sub)
		}
		ix.remove()
		return nil, nil, err
	}
	if name == "git" && len(args) > 0 && (args[0] == "fetch" || args[0] == "pull") {
		// a submodule's fetchRecurseSubmodules in .gitmodules, which the container writes, beats any config
		args = append([]string{args[0], "--no-recurse-submodules"}, args[1:]...)
	}
	if name == "git" { // a command that writes the index must not split the copy again
		args = append([]string{"-c", "core.splitIndex=false"}, args...)
	}
	cmd = pinned(*r, ix.copy, name, args...)
	cmd.Dir = dir
	return cmd, ix.done, nil
}

// pinned is git (or another command) run with the record's git dirs in its environment, and index as its index file
// ("": the git dir's own). Optional locks are off, so git status doesn't rewrite the index just to refresh it.
func pinned(r GitRecord, index, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = r.Worktree
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+r.GitDir, "GIT_COMMON_DIR="+filepath.Join(r.Main, ".git"), "GIT_WORK_TREE="+r.Worktree, "GIT_OPTIONAL_LOCKS=0")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	return cmd
}

// index is a private copy of a recorded worktree's index, taken for one pinned command.
type index struct {
	path, copy string // the git dir's index; the copy, in a 0700 temp dir only the host sees
	orig       []byte // the index as copied; nil when there was none
	base       []byte // the copy before the command ran: orig, or orig unsplit
}

// snapshotIndex copies the worktree's index: only a regular file, opened without following a symlink or blocking
// on a fifo the container may have put there. A split index (its link extension) names a shared index in the git
// dir, which git would read anew each time, and the container can swap: the copy is unsplit, so it holds every entry
// itself, read once.
func snapshotIndex(r GitRecord) (*index, error) {
	ix := &index{path: filepath.Join(r.GitDir, "index")}
	f, err := os.OpenFile(ix.path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("git refused in sandboxed worktree %s: %s can't be read: %v", ShortPath(r.Worktree), ix.path, err)
	default:
		fi, err := f.Stat()
		if err == nil && !fi.Mode().IsRegular() {
			err = errors.New("not a regular file")
		}
		if err == nil {
			ix.orig, err = io.ReadAll(f)
		}
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("git refused in sandboxed worktree %s: %s can't be read: %v", ShortPath(r.Worktree), ix.path, err)
		}
	}
	dir, err := os.MkdirTemp("", "pal-index-")
	if err != nil {
		return nil, err
	}
	ix.copy = filepath.Join(dir, "index")
	ix.base = ix.orig
	if ix.orig == nil {
		return ix, nil
	}
	if err := os.WriteFile(ix.copy, ix.orig, 0o600); err != nil {
		ix.remove()
		return nil, err
	}
	if bytes.Contains(ix.orig, []byte("link")) { // maybe split (or a path holds "link"): unsplitting does no harm
		if out, err := pinned(r, ix.copy, "git", "update-index", "--no-split-index").CombinedOutput(); err != nil {
			ix.remove()
			return nil, fmt.Errorf("git refused in sandboxed worktree %s: %s can't be unsplit: %v: %s", ShortPath(r.Worktree), ix.path, err, bytes.TrimSpace(out))
		}
		if ix.base, err = os.ReadFile(ix.copy); err != nil {
			ix.remove()
			return nil, err
		}
	}
	return ix, nil
}

func (ix *index) remove() { os.RemoveAll(filepath.Dir(ix.copy)) }

// done writes the copy back when git changed it (a merge, a rebase, a reset), as git itself does: through
// index.lock, renamed onto the index, and only when the index is still what was copied. Otherwise git's result is
// not written back, which is an error. The copy goes either way.
func (ix *index) done() error {
	defer ix.remove()
	b, err := os.ReadFile(ix.copy)
	if errors.Is(err, os.ErrNotExist) || err == nil && bytes.Equal(b, ix.base) {
		return nil
	}
	if err != nil {
		return err
	}
	lock := ix.path + ".lock"
	f, err := os.OpenFile(lock, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("%s not updated: %v", ix.path, err)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		cur, rerr := os.ReadFile(ix.path)
		if errors.Is(rerr, os.ErrNotExist) {
			cur, rerr = nil, nil
		}
		if rerr != nil || !bytes.Equal(cur, ix.orig) {
			err = errors.New("it changed while git ran")
		}
	}
	if err == nil {
		err = os.Rename(lock, ix.path)
	}
	if err != nil {
		os.Remove(lock)
		return fmt.Errorf("%s not updated: %v", ix.path, err)
	}
	return nil
}

// submodule is the path of a submodule (a gitlink, mode 160000) in the index file of the recorded worktree ("":
// its git dir's own), "" when it holds none. It is read with pinned git ls-files, which runs nothing inside a
// submodule.
func submodule(r GitRecord, index string) (string, error) {
	cmd := pinned(r, index, "git", "ls-files", "--stage", "-z")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git ls-files in sandboxed worktree %s: %v", ShortPath(r.Worktree), err)
	}
	for _, e := range strings.Split(string(out), "\x00") {
		if meta, path, ok := strings.Cut(e, "\t"); ok && strings.HasPrefix(meta, "160000 ") {
			return path, nil
		}
	}
	return "", nil
}

// checkGitDirs makes sure the record's git dir and the main checkout's .git are real directories, not symlinks.
func checkGitDirs(r GitRecord) error {
	for _, d := range []string{r.GitDir, filepath.Join(r.Main, ".git")} {
		if fi, err := os.Lstat(d); err != nil || !fi.IsDir() {
			return fmt.Errorf("git refused in sandboxed worktree %s: %s is not a directory", ShortPath(r.Worktree), d)
		}
	}
	return nil
}

// CheckWorktreeConfig refuses a main checkout whose .git/config turns on extensions.worktreeConfig: git then reads
// each worktree's config.worktree, which a sandbox's container can write, whatever the environment says. The file
// is read with git config --file, run directly in main.
func CheckWorktreeConfig(main string) error {
	cfg := filepath.Join(main, ".git", "config")
	cmd := exec.Command("git", "config", "--file", cfg, "--type=bool", "--get", "extensions.worktreeConfig")
	cmd.Dir = main
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1: // not set
		return nil
	case err != nil:
		return fmt.Errorf("can't read extensions.worktreeConfig in %s: %v", cfg, err)
	case strings.TrimSpace(string(out)) == "true":
		return fmt.Errorf("extensions.worktreeConfig is on in %s: a sandboxed worktree can't use it", cfg)
	}
	return nil
}

// CheckGitFiles makes sure the git files of the recorded worktree say what the record does, before anything (wt
// remove) follows them: its .git file names the recorded git dir, the git dir's commondir is the main checkout's
// .git and its gitdir names the worktree's .git file, extensions.worktreeConfig is off, and its index holds no
// submodule (wt would run git status in it, unpinned). Run it while the container is stopped, so they can't change
// under it.
func CheckGitFiles(r GitRecord) error {
	changed := func(file, what string) error {
		return fmt.Errorf("%s was changed from inside the sandbox: %s", file, what)
	}
	if err := checkGitDirs(r); err != nil {
		return err
	}
	common := filepath.Join(r.Main, ".git")
	file := filepath.Join(r.Worktree, ".git")
	if fi, err := os.Lstat(file); err != nil || !fi.Mode().IsRegular() {
		return changed(file, "it is no regular file")
	}
	if p, err := readPointer(file, "gitdir: ", r.Worktree); err != nil || p != filepath.Clean(r.GitDir) {
		return changed(file, "it no longer names git dir "+r.GitDir)
	}
	if p, err := readPointer(filepath.Join(r.GitDir, "commondir"), "", r.GitDir); err != nil || !sameDir(p, common) {
		return changed(filepath.Join(r.GitDir, "commondir"), "it no longer names "+common)
	}
	back := filepath.Join(r.GitDir, "gitdir")
	p, err := readPointer(back, "", r.GitDir)
	if err == nil && p != file {
		fa, err1 := os.Lstat(p)
		fb, err2 := os.Lstat(file)
		if err1 != nil || err2 != nil || !os.SameFile(fa, fb) {
			err = errors.New("elsewhere")
		}
	}
	if err != nil {
		return changed(back, "it no longer names "+file)
	}
	if err := CheckWorktreeConfig(r.Main); err != nil {
		return err
	}
	if sub, err := submodule(r, ""); err != nil || sub != "" {
		if err == nil {
			err = changed(filepath.Join(r.GitDir, "index"), "it holds submodule "+sub)
		}
		return err
	}
	return nil
}

// readPointer is the path a git file names after prefix, relative to base when it is not absolute, cleaned.
func readPointer(file, prefix, base string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	p, ok := strings.CutPrefix(strings.TrimSpace(string(b)), prefix)
	if !ok || p == "" {
		return "", fmt.Errorf("%s names no path", file)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	return filepath.Clean(p), nil
}
