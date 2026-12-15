package review

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
)

// A diff as a source: the changes of a scope, parsed from git's unified diff so each line keeps its old and new
// line numbers, syntax highlighted, with the changed words of a changed line marked.

type diffLine struct {
	Kind     byte // ' ' context, '+' added, '-' removed
	Old, New int  // line numbers, 0 on the side the line doesn't exist
	Text     string
	Segs     []seg
	Marks    []span
}

type hunk struct {
	Header string // the text after the @@ ranges, usually the enclosing function
	Lines  []diffLine
}

type fileDiff struct {
	Path, OldPath string
	Status        byte   // 'A' added or untracked, 'M' modified, 'D' deleted, 'R' renamed
	Note          string // shown instead of hunks: binary, too large
	Hunks         []hunk
	Add, Del      int
}

const (
	maxUntrackedBytes = 512 << 10
	tabWidth          = 4
)

var hunkRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$`)

// Scope is the changes a diff shows.
type Scope struct {
	// Kind is "uncommitted" (the worktree against HEAD, untracked files too), "staged", "branch" (the branch
	// against Base), "commit" (Ref's own changes) or "range" (git diff Ref).
	Kind string
	Ref  string // commit: the commit; range: a..b or a...b
	Base string // branch: what it is compared to, e.g. origin/main
	// Subject is the commit's subject.
	Subject string
}

// ParseScope reads a scope as typed: uncommitted (or nothing), staged, branch, a commit, or a range (a..b).
func ParseScope(root, s string) (Scope, error) {
	switch s {
	case "", "uncommitted":
		return Scope{Kind: "uncommitted"}, nil
	case "staged":
		return Scope{Kind: "staged"}, nil
	case "branch":
		def := core.DefaultBranch(root)
		for _, base := range []string{"origin/" + def, def} {
			if _, err := core.Run(root, "git", "rev-parse", "--verify", "--quiet", base+"^{commit}"); err == nil {
				return Scope{Kind: "branch", Base: base}, nil
			}
		}
		return Scope{}, fmt.Errorf("no branch %s or origin/%s to compare the branch with", def, def)
	}
	if left, right, ok := strings.Cut(s, ".."); ok {
		for _, end := range []string{left, strings.TrimPrefix(right, ".")} {
			if end == "" {
				continue // HEAD
			}
			if _, err := core.Run(root, "git", "rev-parse", "--verify", "--quiet", end+"^{commit}"); err != nil {
				return Scope{}, fmt.Errorf("%q in %q is no commit", end, s)
			}
		}
		return Scope{Kind: "range", Ref: s}, nil
	}
	sha, err := core.Run(root, "git", "rev-parse", "--verify", "--quiet", "--short", s+"^{commit}")
	if err != nil {
		return Scope{}, fmt.Errorf("%q is no commit: uncommitted, staged, branch, a commit or a range (a..b)", s)
	}
	subject, _ := core.Run(root, "git", "log", "-1", "--format=%s", sha)
	return Scope{Kind: "commit", Ref: sha, Subject: subject}, nil
}

func (sc Scope) String() string {
	switch sc.Kind {
	case "branch":
		return "branch vs " + strings.TrimPrefix(sc.Base, "origin/")
	case "commit":
		return sc.Ref + " " + sc.Subject
	case "range":
		return sc.Ref
	}
	return sc.Kind + " changes"
}

type diffSource struct {
	root  string
	scope Scope
}

func (d diffSource) title() string { return d.scope.String() }
func (d diffSource) numbers() bool { return true }
func (d diffSource) noun() string  { return "diff" }

// git runs git in root and returns its whole output, untrimmed (a diff's last line may be a blank context line),
// or an error carrying the last line of what git said. In a sandboxed worktree it runs pinned, or is refused (see
// core.Command).
func git(root string, args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd, done, err := core.Command(root, "git", append([]string{"-c", "core.quotePath=false", "-c", "diff.suppressBlankEmpty=false"}, args...)...)
	if err != nil {
		return "", err
	}
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if derr := done(); err == nil {
		err = derr
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return string(b), nil
}

// diffState is what a diff's content is made from: git's diff and the untracked files.
type diffState struct {
	raw       string
	untracked []string
}

// read runs git for the scope's diff and lists the untracked files, without reading them: their size and time
// stand for them in the key.
func (d diffSource) read() snapshot {
	opts := []string{"--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", "-M", "-U3"}
	diff := func(more ...string) (string, error) {
		return git(d.root, append(append([]string{"diff"}, opts...), more...)...)
	}
	var st diffState
	var err error
	switch d.scope.Kind {
	case "staged":
		st.raw, err = diff("--cached")
	case "branch":
		st.raw, err = diff(d.scope.Base + "...HEAD")
	case "range":
		st.raw, err = diff(d.scope.Ref)
	case "commit":
		st.raw, err = git(d.root, append(append([]string{"show", "--format=", "--diff-merges=first-parent"}, opts...), d.scope.Ref)...)
	default:
		if _, e := git(d.root, "rev-parse", "--verify", "--quiet", "HEAD"); e != nil {
			var empty string // no commit yet: the tracked files against nothing
			if empty, err = git(d.root, "hash-object", "-t", "tree", "/dev/null"); err == nil {
				st.raw, err = diff(strings.TrimSpace(empty))
			}
		} else {
			st.raw, err = diff("HEAD")
		}
		if err == nil {
			var list string
			list, err = git(d.root, "ls-files", "--others", "--exclude-standard", "-z")
			for _, p := range strings.Split(list, "\x00") {
				if p != "" {
					st.untracked = append(st.untracked, p)
				}
			}
		}
	}
	if err != nil {
		return snapshot{key: "error\x00" + err.Error(), err: err}
	}
	return snapshot{key: st.raw + "\x00" + strings.Join(st.untracked, "\x00") + untrackedStamp(d.root, st.untracked), data: st}
}

func (d diffSource) render(s snapshot, _ int) content {
	if s.err != nil {
		return content{rows: []row{{kind: rowNote, text: s.err.Error()}}, summary: "git failed"}
	}
	st, _ := s.data.(diffState)
	files := parseDiff(st.raw)
	for _, path := range st.untracked {
		files = append(files, untrackedFile(d.root, path))
	}
	var c content
	add, del := 0, 0
	for i := range files {
		f := &files[i]
		highlight(f)
		markWords(f)
		add, del = add+f.Add, del+f.Del
		c.index = append(c.index, entry{label: f.Path, status: f.Status, add: f.Add, del: f.Del, path: f.Path})
		c.rows = append(c.rows, fileRows(f, i > 0)...)
	}
	c.summary = fmt.Sprintf("%d files +%d -%d", len(files), add, del)
	if len(files) == 1 {
		c.summary = fmt.Sprintf("1 file +%d -%d", add, del)
	}
	return c
}

// fileRows is a file's header, then its hunks' lines.
func fileRows(f *fileDiff, gap bool) []row {
	var rows []row
	if gap {
		rows = append(rows, row{kind: rowGap, path: f.Path})
	}
	rows = append(rows, row{kind: rowFile, path: f.Path, status: f.Status, add: f.Add, del: f.Del, text: f.OldPath})
	if f.Note != "" {
		rows = append(rows, row{kind: rowNote, path: f.Path, text: f.Note})
	}
	for _, h := range f.Hunks {
		rows = append(rows, row{kind: rowHunk, path: f.Path, text: h.Header})
		changed := false
		for _, l := range h.Lines {
			r := row{kind: rowLine, path: f.Path, side: l.Kind, old: l.Old, new: l.New, lo: l.New, hi: l.New,
				segs: l.Segs, marks: l.Marks, src: l.Text, fixed: true}
			if l.Kind == '-' {
				r.lo, r.hi = l.Old, l.Old
			}
			if r.segs == nil {
				r.segs = []seg{{Text: l.Text}}
			}
			r.stop = l.Kind != ' ' && !changed
			changed = l.Kind != ' '
			rows = append(rows, r)
		}
	}
	return rows
}

// parseDiff reads git's unified diff. Each hunk's header says how many lines it has on each side, which is how a
// blank context line (git writes it as an empty line with diff.suppressBlankEmpty) is told from the end of the text.
func parseDiff(out string) []fileDiff {
	var files []fileDiff
	var f *fileDiff
	var h *hunk
	var oldN, newN, oldLeft, newLeft int
	for _, l := range strings.Split(out, "\n") {
		if h != nil && (oldLeft > 0 || newLeft > 0) {
			if l == "" {
				l = " " // a blank context line
			}
			text := clean(l[1:])
			switch l[0] {
			case ' ':
				h.Lines = append(h.Lines, diffLine{Kind: ' ', Old: oldN, New: newN, Text: text})
				oldN, newN, oldLeft, newLeft = oldN+1, newN+1, oldLeft-1, newLeft-1
			case '+':
				h.Lines = append(h.Lines, diffLine{Kind: '+', New: newN, Text: text})
				newN, newLeft = newN+1, newLeft-1
				f.Add++
			case '-':
				h.Lines = append(h.Lines, diffLine{Kind: '-', Old: oldN, Text: text})
				oldN, oldLeft = oldN+1, oldLeft-1
				f.Del++
			}
			continue // "\ No newline at end of file" says nothing the lines don't
		}
		if strings.HasPrefix(l, "diff --git ") {
			files = append(files, fileDiff{Status: 'M'})
			f, h = &files[len(files)-1], nil
			if i := strings.LastIndex(l, " b/"); i >= 0 {
				f.Path = clean(l[i+3:])
			}
			continue
		}
		if f == nil {
			continue
		}
		if m := hunkRe.FindStringSubmatch(l); m != nil {
			oldN, _ = strconv.Atoi(m[1])
			newN, _ = strconv.Atoi(m[3])
			oldLeft, newLeft = count(m[2]), count(m[4])
			f.Hunks = append(f.Hunks, hunk{Header: clean(m[5])})
			h = &f.Hunks[len(f.Hunks)-1]
			continue
		}
		if h != nil {
			continue // past a hunk's last line: only "\ No newline" or the next file's header follows
		}
		// extended header lines between "diff --git" and the first hunk
		switch {
		case strings.HasPrefix(l, "new file mode"):
			f.Status = 'A'
		case strings.HasPrefix(l, "deleted file mode"):
			f.Status = 'D'
		case strings.HasPrefix(l, "rename from "):
			f.Status, f.OldPath = 'R', diffPath(strings.TrimPrefix(l, "rename from "), "")
		case strings.HasPrefix(l, "rename to "):
			f.Path = diffPath(strings.TrimPrefix(l, "rename to "), "")
		case strings.HasPrefix(l, "+++ ") && l != "+++ /dev/null":
			f.Path = diffPath(strings.TrimPrefix(l, "+++ "), "b/")
		case strings.HasPrefix(l, "--- ") && l != "--- /dev/null" && f.Status == 'D':
			f.Path = diffPath(strings.TrimPrefix(l, "--- "), "a/")
		case strings.HasPrefix(l, "Binary files"):
			f.Note = "binary file"
		}
	}
	return files
}

// count is a hunk header's line count: absent means 1.
func count(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

// diffPath is a path as git writes it in a header line: without prefix, unquoted when git quoted it (a name with
// a control character or a quote), and without the tab git puts after a name holding a space.
func diffPath(s, prefix string) string {
	s = strings.TrimSuffix(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	return clean(strings.TrimPrefix(s, prefix))
}

// untrackedFile shows a new file as one hunk of added lines, the way `git diff` would after `git add -N`.
func untrackedFile(root, path string) fileDiff {
	f := fileDiff{Path: clean(path), Status: 'A'}
	info, err := os.Lstat(filepath.Join(root, path))
	switch {
	case err != nil || !info.Mode().IsRegular():
		f.Note = "not a regular file"
		return f
	case info.Size() > maxUntrackedBytes:
		f.Note = "too large to show"
		return f
	}
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		f.Note = "binary file"
		return f
	}
	if len(b) == 0 {
		f.Note = "empty file"
		return f
	}
	h := hunk{}
	for i, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		h.Lines = append(h.Lines, diffLine{Kind: '+', New: i + 1, Text: clean(l)})
	}
	f.Hunks, f.Add = []hunk{h}, len(h.Lines)
	return f
}

// untrackedStamp changes when an untracked file changes, which the diff text alone wouldn't show.
func untrackedStamp(root string, untracked []string) string {
	var b strings.Builder
	for _, path := range untracked {
		if info, err := os.Stat(filepath.Join(root, path)); err == nil {
			b.WriteString(strconv.FormatInt(info.ModTime().UnixNano(), 36))
			b.WriteString(strconv.FormatInt(info.Size(), 36))
		}
	}
	return b.String()
}
