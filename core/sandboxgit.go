package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// GitRecord is the host's record of a sandboxed linked worktree, written when its space opens (see sandbox.Ensure):
// its main checkout, the worktree and the worktree's git dir in <main>/.git/worktrees. The container can write the
// worktree's .git file and its git dir, not the record, so git that pal runs in the worktree uses the record's
// paths, never what those files say (see Command). Branch is the worktree's branch when the record was first written,
// before any container ran ("": detached, unreadable, or a record from before pal recorded it); only that branch is
// ever deleted with the worktree.
type GitRecord struct {
	Main     string `json:"main"`
	Worktree string `json:"worktree"`
	GitDir   string `json:"gitdir"`
	Branch   string `json:"branch,omitempty"`
	Name     string `json:"-"` // the container, whose state dir holds the record
}

// HeadBranch is the branch that the HEAD in gitDir points at; "" when it is detached, can't be read, is no regular
// file (a symlink, say) or names a branch with control characters.
func HeadBranch(gitDir string) string {
	head := filepath.Join(gitDir, "HEAD")
	if fi, err := os.Lstat(head); err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	b, err := os.ReadFile(head)
	if err != nil {
		return ""
	}
	name, ok := strings.CutPrefix(strings.TrimRight(string(b), " \t\r\n"), "ref: refs/heads/")
	if !ok || strings.ContainsFunc(name, unicode.IsControl) { // git allows no control characters in a branch name
		return ""
	}
	return name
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

// Command is the command name args… to run in dir. In a sandboxed worktree (one with a record) it is pinned: git (and
// the git that gh runs) gets GIT_DIR, GIT_COMMON_DIR and GIT_WORK_TREE from the record, whatever the worktree's .git
// file or git dir say, and config that keeps git out of submodules (see pinnedConfig). The container can put a
// submodule in the worktree's index at any time, under config it controls, so git is run in ways that never run git
// inside one, whatever the index holds: only the subcommands pal uses are allowed, status and diff get
// --ignore-submodules=dirty and fetch gets --no-recurse-submodules (both beat .gitmodules, which the container
// writes), and an argument that recurses into submodules or loosens that is refused, as are git stash but for list,
// show and a quiet pop or apply (see gitArgs).
// It is refused when that can't be made safe: the record can't be read, its git dirs are no real directories, the
// main checkout's config turns on extensions.worktreeConfig, the index is no regular file, git is asked for anything
// else, or name is wt (which ignores the pinned environment). Anywhere else it is exec.Command run in dir, as it
// always was.
func Command(dir, name string, args ...string) (cmd *exec.Cmd, err error) {
	r, err := RecordFor(dir)
	if err != nil {
		return nil, err
	}
	if r == nil {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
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
	if err := checkIndex(*r); err != nil {
		return nil, err
	}
	if name == "git" {
		if args, err = gitArgs(*r, args); err != nil {
			return nil, err
		}
	}
	cmd = pinned(*r, name, args...)
	cmd.Dir = dir
	return cmd, nil
}

// pinned is git (or another command) run with the record's git dirs and pinnedConfig in its environment. Optional
// locks are off, so git status doesn't rewrite the index just to refresh it.
func pinned(r GitRecord, name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.Dir = r.Worktree
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+r.GitDir, "GIT_COMMON_DIR="+filepath.Join(r.Main, ".git"), "GIT_WORK_TREE="+r.Worktree, "GIT_OPTIONAL_LOCKS=0")
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT")) // numbered after what the environment sets already
	for i, kv := range pinnedConfig {
		cmd.Env = append(cmd.Env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n+i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n+i, kv[1]))
	}
	cmd.Env = append(cmd.Env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n+len(pinnedConfig)))
	return cmd
}

// pinnedConfig is set for every pinned command, through GIT_CONFIG_COUNT: it beats the user's config, and
// .gitmodules can't set it.
var pinnedConfig = [][2]string{
	{"submodule.recurse", "false"},
	{"diff.submodule", "short"},
	{"status.submoduleSummary", "false"},
	{"fetch.recurseSubmodules", "false"},
	{"rebase.autoStash", "false"},
	{"merge.autoStash", "false"},
}

// gitSubcommands are the git subcommands pal runs, or may run, in a worktree.
var gitSubcommands = map[string]bool{
	"rev-parse": true, "symbolic-ref": true, "branch": true, "for-each-ref": true, "remote": true, "log": true,
	"show": true, "rev-list": true, "cherry": true, "merge-base": true, "cat-file": true, "hash-object": true,
	"ls-files": true, "status": true, "diff": true, "fetch": true, "merge": true, "rebase": true, "stash": true,
}

// deniedGitOptions could run git in a submodule, or undo what pinned git inserts to keep it out of them.
var deniedGitOptions = []string{
	"--recurse-submodules", "--no-recurse-submodules", "--submodule", "--ignore-submodules", "--no-ignore-submodules",
	"--autostash",
}

// deniedGitArg is whether a, an arg after the subcommand, is a long option that mentions submodules, starts with
// --autostash, or is named by an abbreviation git may take for a denied option.
func deniedGitArg(a string) bool {
	if !strings.HasPrefix(a, "--") || a == "--" {
		return false
	}
	if strings.Contains(a, "submodule") || strings.HasPrefix(a, "--autostash") {
		return true
	}
	name, _, _ := strings.Cut(a, "=")
	return slices.ContainsFunc(deniedGitOptions, func(o string) bool { return strings.HasPrefix(o, name) })
}

// gitArgs are git's args for a pinned run: leading -c pairs, then an allowed subcommand, with what keeps it out of
// submodules inserted right after it. Anything that could run git in a submodule is refused.
func gitArgs(r GitRecord, args []string) ([]string, error) {
	i := 0
	for i+1 < len(args) && args[i] == "-c" {
		i += 2
	}
	refused := func(sub, why string) error {
		return fmt.Errorf("git %s refused in sandboxed worktree %s: %s", sub, ShortPath(r.Worktree), why)
	}
	if i >= len(args) {
		return nil, refused("without a subcommand", "pal doesn't run it there")
	}
	sub, rest := args[i], args[i+1:]
	if strings.HasPrefix(sub, "-") {
		return nil, refused(sub, "pal runs git there only with -c options before the subcommand")
	}
	if !gitSubcommands[sub] {
		return nil, refused(sub, "pal doesn't run it there")
	}
	for _, a := range rest {
		if deniedGitArg(a) {
			return nil, refused(sub, a+" could run git in a submodule, under config its container can write")
		}
	}
	var insert string
	switch sub {
	case "stash":
		verb := "push"
		if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			verb = rest[0]
		}
		switch verb {
		case "list", "show":
		case "pop", "apply": // without -q they run git status, which looks inside submodules
			if !slices.Contains(rest, "-q") && !slices.Contains(rest, "--quiet") {
				return nil, refused(sub, verb+" without -q runs git status, which could run git in a submodule, under config its container can write")
			}
		default: // push, save and create diff the worktree, which runs git status in a submodule whose commit didn't move
			return nil, refused(sub, verb+" could run git in a submodule, under config its container can write")
		}
	case "status", "diff":
		insert = "--ignore-submodules=dirty"
	case "fetch": // a submodule's fetchRecurseSubmodules in .gitmodules beats any config
		insert = "--no-recurse-submodules"
	}
	if insert == "" {
		return args, nil
	}
	return slices.Concat(args[:i+1], []string{insert}, rest), nil
}

// checkIndex refuses a worktree whose index exists and is no regular file (a symlink, a fifo, a directory). It is
// best effort, not a boundary: git would hang on a fifo the container put there.
func checkIndex(r GitRecord) error {
	index := filepath.Join(r.GitDir, "index")
	if fi, err := os.Lstat(index); err == nil && !fi.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("git refused in sandboxed worktree %s: %s is not a regular file", ShortPath(r.Worktree), index)
	}
	return nil
}

// Submodule is the path of a submodule (a gitlink, mode 160000) in the recorded worktree's index, "" when it holds
// none. It is read with pinned git ls-files, which runs nothing inside a submodule.
func Submodule(r GitRecord) (string, error) {
	if err := checkIndex(r); err != nil {
		return "", err
	}
	out, err := pinned(r, "git", "ls-files", "--stage", "-z").Output()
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
	if err := CheckWorktreeConfig(r.Main); err != nil {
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
