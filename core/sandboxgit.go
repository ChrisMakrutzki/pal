package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	path := GitRecordPath(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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

// Command is the command name args… to run in dir. In a sandboxed worktree (one with a record) it is pinned: git
// (and the git that gh runs) gets GIT_DIR, GIT_COMMON_DIR and GIT_WORK_TREE from the record, whatever the worktree's
// .git file or git dir say, and it is refused when that can't be made safe: the record can't be read, its git dirs
// are no real directories, the main checkout's config turns on extensions.worktreeConfig, or name is wt (which
// ignores the pinned environment). Anywhere else it is exec.Command run in dir, as it always was.
func Command(dir, name string, args ...string) (*exec.Cmd, error) {
	r, err := RecordFor(dir)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if r == nil {
		return cmd, nil
	}
	if name == "wt" {
		return nil, fmt.Errorf("wt refused in %s: it is a sandboxed worktree, and wt follows git files its container can change", ShortPath(r.Worktree))
	}
	if err := checkGitDirs(*r); err != nil {
		return nil, err
	}
	if err := CheckWorktreeConfig(r.Main); err != nil {
		return nil, err
	}
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+r.GitDir, "GIT_COMMON_DIR="+filepath.Join(r.Main, ".git"), "GIT_WORK_TREE="+r.Worktree)
	return cmd, nil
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
// .git and its gitdir names the worktree's .git file, and extensions.worktreeConfig is off. Run it while the
// container is stopped, so they can't change under it.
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
	return CheckWorktreeConfig(r.Main)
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
