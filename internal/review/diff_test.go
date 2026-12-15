package review

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/core"
)

// repo is a new git repository with one commit holding files.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.email", "alice@example.com")
	run("config", "user.name", "alice")
	for name, text := range files {
		write(t, dir, name, text)
	}
	run("add", "-A")
	run("commit", "-q", "-m", "first")
	return dir
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestParseDiffHeaders(t *testing.T) {
	out := `diff --git a/old.go b/new.go
similarity index 90%
rename from old.go
rename to new.go
index 1..2 100644
--- a/old.go
+++ b/new.go
@@ -1 +1 @@
-a
+b
diff --git a/gone.go b/gone.go
deleted file mode 100644
index 1..0
--- a/gone.go
+++ /dev/null
@@ -1,2 +0,0 @@
-x
-y
diff --git a/img.png b/img.png
index 1..2 100644
Binary files a/img.png and b/img.png differ
diff --git a/my file.go b/my file.go
index 1..2 100644
--- a/my file.go
+++ b/my file.go
@@ -1 +1 @@
-old
\ No newline at end of file
+new
\ No newline at end of file
`
	files := parseDiff(out)
	if len(files) != 4 {
		t.Fatalf("%d files: %+v", len(files), files)
	}
	if f := files[0]; f.Status != 'R' || f.OldPath != "old.go" || f.Path != "new.go" || f.Add != 1 || f.Del != 1 {
		t.Errorf("rename: %+v", f)
	}
	if f := files[1]; f.Status != 'D' || f.Path != "gone.go" || f.Del != 2 || f.Add != 0 {
		t.Errorf("deletion: %+v", f)
	}
	if f := files[2]; f.Path != "img.png" || f.Note != "binary file" || len(f.Hunks) != 0 {
		t.Errorf("binary: %+v", f)
	}
	f := files[3]
	if f.Path != "my file.go" {
		t.Errorf("a path with a space: %q", f.Path)
	}
	if l := f.Hunks[0].Lines; len(l) != 2 || l[0].Text != "old" || l[1].Text != "new" || l[1].New != 1 {
		t.Errorf("no newline at the end: %+v", l)
	}
}

// git leaves a blank context line empty (diff.suppressBlankEmpty), and it may be the diff's very last line.
func TestParseDiffCountsBlankContextLines(t *testing.T) {
	out := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,4 +1,4 @@\n x\n\n-y\n+z\n\n"
	l := parseDiff(out)[0].Hunks[0].Lines
	if len(l) != 5 {
		t.Fatalf("%d lines: %+v", len(l), l)
	}
	if l[1].Kind != ' ' || l[1].Old != 2 || l[1].New != 2 || l[2].Old != 3 || l[3].New != 3 || l[4].Kind != ' ' || l[4].New != 4 {
		t.Errorf("lines: %+v", l)
	}
}

func TestDiffWithSuppressBlankEmpty(t *testing.T) {
	dir := repo(t, map[string]string{"a.txt": "1\n\n3\n4\n\n"})
	gitIn(t, dir, "config", "diff.suppressBlankEmpty", "true")
	write(t, dir, "a.txt", "1\n\nthree\n4\n\n")
	sc, _ := ParseScope(dir, "")
	s := diffSource{dir, sc}
	c := s.render(s.read(), 80)
	var last row
	for _, r := range c.rows {
		if r.kind == rowLine {
			last = r
			if r.side == '+' && (r.new != 3 || r.src != "three") {
				t.Errorf("added line: %+v", r)
			}
		}
	}
	if last.new != 5 || last.old != 5 || last.src != "" {
		t.Errorf("the trailing blank context line: %+v", last)
	}
}

func TestCleanControlCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"crlf\r":      "crlf␍",
		"\x1b[2Jboom": "␛[2Jboom",
		"a\rb":        "a␍b",
		"\tx":         "    x",
		"ab\tx":       "ab  x",
		"bell\x07":    "bell␇",
		"del\x7f":     "del␡",
		"c1\u009b31m": "c1�31m",
		"plain é":     "plain é",
		"bad\xffbyte": "bad�byte",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

// A changed line of a CRLF file without a lexer shows its text, and a lone CR inside a highlighted line keeps the
// lines after it where they are.
func TestDiffShowsControlCharacters(t *testing.T) {
	out := "diff --git a/w.txt b/w.txt\n--- a/w.txt\n+++ b/w.txt\n@@ -1 +1 @@\n-old\r\n+new\r\n" +
		"diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n-a := 1\r // x\n+a := 2\r // x\n b := \"\x1b[2J\"\n"
	files := parseDiff(out)
	if l := files[0].Hunks[0].Lines; l[1].Text != "new␍" {
		t.Errorf("CRLF line: %q", l[1].Text)
	}
	f := files[1]
	highlight(&f)
	l := f.Hunks[0].Lines
	if got := text(l[1].Segs); got != "a := 2␍ // x" {
		t.Errorf("highlighted line with a CR: %q", got)
	}
	if got := text(l[2].Segs); got != `b := "␛[2J"` {
		t.Errorf("the line after it: %q", got)
	}
}

func TestUntrackedFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "new.txt", "one\n\ttwo\r\n")
	write(t, dir, "bin", "a\x00b")
	write(t, dir, "empty", "")
	write(t, dir, "big", strings.Repeat("x", maxUntrackedBytes+1))
	os.Symlink("new.txt", filepath.Join(dir, "link"))
	f := untrackedFile(dir, "new.txt")
	if f.Status != 'A' || f.Add != 2 || f.Hunks[0].Lines[1].Text != "    two␍" || f.Hunks[0].Lines[1].New != 2 {
		t.Errorf("text file: %+v", f)
	}
	for name, note := range map[string]string{"bin": "binary file", "empty": "empty file", "big": "too large to show",
		"link": "not a regular file", "missing": "not a regular file"} {
		if f := untrackedFile(dir, name); f.Note != note || len(f.Hunks) != 0 {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func TestParseScope(t *testing.T) {
	dir := repo(t, map[string]string{"a.txt": "1\n"})
	write(t, dir, "a.txt", "2\n")
	gitIn(t, dir, "commit", "-qam", "second")
	for in, kind := range map[string]string{"": "uncommitted", "uncommitted": "uncommitted", "staged": "staged",
		"branch": "branch", "HEAD": "commit", "HEAD~1..HEAD": "range", "HEAD~1...": "range"} {
		sc, err := ParseScope(dir, in)
		if err != nil || sc.Kind != kind {
			t.Errorf("%q: %+v %v", in, sc, err)
		}
	}
	if sc, _ := ParseScope(dir, "HEAD"); sc.Subject != "second" || sc.Ref == "" {
		t.Errorf("commit: %+v", sc)
	}
	if sc, _ := ParseScope(dir, "branch"); sc.Base != "main" {
		t.Errorf("branch without origin: %+v", sc)
	}
	for _, bad := range []string{"nope", "nope..HEAD", "HEAD..nope"} {
		if _, err := ParseScope(dir, bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	gitIn(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone") // a default branch that is not there
	if _, err := ParseScope(dir, "branch"); err == nil || !strings.Contains(err.Error(), "to compare") {
		t.Errorf("branch without a base: %v", err)
	}
}

func TestEmpty(t *testing.T) {
	dir := repo(t, map[string]string{"a.txt": "1\n"})
	sc, _ := ParseScope(dir, "")
	if empty, err := Empty(dir, sc); !empty || err != nil {
		t.Errorf("clean worktree: %v %v", empty, err)
	}
	write(t, dir, "b.txt", "new\n")
	if empty, err := Empty(dir, sc); empty || err != nil {
		t.Errorf("an untracked file: %v %v", empty, err)
	}
	staged, _ := ParseScope(dir, "staged")
	if empty, err := Empty(dir, staged); !empty || err != nil {
		t.Errorf("nothing staged: %v %v", empty, err)
	}
	if _, err := Empty(dir, Scope{Kind: "range", Ref: "nope..HEAD"}); err == nil {
		t.Error("a failing git diff is no error")
	}
}

// A git failure shows as a note in the viewer, not as an empty diff.
func TestDiffShowsGitError(t *testing.T) {
	dir := repo(t, map[string]string{"a.txt": "1\n"})
	s := diffSource{dir, Scope{Kind: "range", Ref: "nope..HEAD"}}
	c := s.render(s.read(), 80)
	if len(c.rows) != 1 || c.rows[0].kind != rowNote || !strings.Contains(c.rows[0].text, "git diff") {
		t.Errorf("rows: %+v", c.rows)
	}
}

func TestDiffWithoutCommits(t *testing.T) {
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	write(t, dir, "a.txt", "1\n")
	gitIn(t, dir, "add", "a.txt")
	write(t, dir, "b.txt", "2\n")
	sc, _ := ParseScope(dir, "")
	s := diffSource{dir, sc}
	var paths []string
	for _, e := range s.render(s.read(), 80).index {
		paths = append(paths, e.path)
	}
	if strings.Join(paths, " ") != "a.txt b.txt" {
		t.Errorf("files: %v", paths)
	}
}

// In a sandboxed worktree (one with a record), the diff's git uses the recorded git dirs, not the commondir its
// container rewrote to a copy of .git whose config runs a command.
func TestDiffInSandboxedWorktree(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, w := filepath.Join(root, "m"), filepath.Join(root, "m.feat")
	g, marker := filepath.Join(main, ".git", "worktrees", "m.feat"), filepath.Join(root, "PWNED")
	if err := os.Rename(repo(t, map[string]string{"a.txt": "a\n"}), main); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "worktree", "add", "-q", "-b", "feat", w)
	write(t, w, "a.txt", "b\n")
	copyDir := filepath.Join(w, "copy")
	if out, err := exec.Command("cp", "-R", filepath.Join(main, ".git"), copyDir).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}
	gitIn(t, main, "config", "--file", filepath.Join(copyDir, "config"), "core.fsmonitor", "touch "+marker+"; false")
	write(t, g, "commondir", copyDir+"\n")

	if _, err := git(w, "diff"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("without a record: no marker; the fixture is no attack")
	}
	os.Remove(marker)

	rec := core.GitRecord{Main: main, Worktree: w, GitDir: g}
	if err := core.WriteGitRecord(core.SandboxName(main, w), rec); err != nil {
		t.Fatal(err)
	}
	out, err := git(w, "diff")
	if err != nil || !strings.Contains(out, "+b") {
		t.Errorf("diff: %q %v", out, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the container's config ran on the host")
	}
}

// A submodule the container added to a sandboxed worktree's index would run its own config: the diff is refused,
// naming the index.
func TestDiffInSandboxedWorktreeSubmodule(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, w := filepath.Join(root, "m"), filepath.Join(root, "m.feat")
	g, marker := filepath.Join(main, ".git", "worktrees", "m.feat"), filepath.Join(root, "PWNED")
	if err := os.Rename(repo(t, map[string]string{"a.txt": "a\n"}), main); err != nil {
		t.Fatal(err)
	}
	gitIn(t, main, "worktree", "add", "-q", "-b", "feat", w)
	sub := filepath.Join(w, "sub")
	gitIn(t, w, "init", "-q", sub)
	gitIn(t, sub, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "sub")
	sha, err := git(sub, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	gitIn(t, w, "update-index", "--add", "--cacheinfo", "160000,"+strings.TrimSpace(sha)+",sub")
	gitIn(t, sub, "config", "core.fsmonitor", "touch "+marker+"; false")
	write(t, w, "a.txt", "b\n")

	if _, err := git(w, "diff"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("without a record: no marker; the fixture is no attack")
	}
	os.Remove(marker)

	if err := core.WriteGitRecord(core.SandboxName(main, w), core.GitRecord{Main: main, Worktree: w, GitDir: g}); err != nil {
		t.Fatal(err)
	}
	if _, err := git(w, "diff"); err == nil || !strings.Contains(err.Error(), filepath.Join(g, "index")) {
		t.Errorf("diff: %v, want refused naming the index", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the submodule's config ran on the host")
	}
}
