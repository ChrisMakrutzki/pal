package pal

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
	"github.com/ChrisMakrutzki/pal/internal/review"
)

// diff show and doc show: the viewer (internal/review) runs in a pane beside the terminal that asked for it, and
// with --wait the asking pal blocks until the person closes it, returning their verdict and comments. The two
// talk through a result file: the viewer's pal (--here --result <file>) writes <file>.pid when it starts and
// the result when it ends.

var showFlags = []Arg{
	{Name: "wait", Flag: true, Bool: true, Description: "let the person comment, wait until they close it, and return their verdict and comments"},
	{Name: "timeout", Flag: true, Optional: true, Description: "seconds --wait waits (default: until it is closed)"},
	{Name: "here", Flag: true, Bool: true, Description: "show it in this terminal instead of a pane beside it"},
	{Name: "result", Flag: true, Optional: true, Description: "with --here: also write the result to this file (how --wait hears of it)"},
}

func init() {
	for _, p := range []Primitive{
		{Name: "diff.show", Run: diffShow,
			Description: "show a diff beside this terminal: unified, changed words marked; with --wait the person comments on lines and approves or asks for changes",
			Args: append([]Arg{{Name: "scope", Optional: true, Default: "uncommitted", Complete: "scope",
				Description: "uncommitted (against HEAD, untracked files too), staged, branch (against the default branch), a commit, or a range a..b"}},
				showFlags...)},
		{Name: "doc.show", Run: docShow,
			Description: "show a Markdown file (a plan, notes) rendered beside this terminal; with --wait the person comments on lines and approves or asks for changes",
			Args:        append([]Arg{{Name: "file", Complete: "markdown", Description: "the Markdown file"}}, showFlags...)},
	} {
		primitives[p.Name] = p
	}
}

// scopeCandidates are the scopes with a name, then the branch's latest commits.
func scopeCandidates(c *Ctx, _ Arg) ([]Candidate, error) {
	out := []Candidate{
		{Value: "uncommitted", Detail: "the worktree against HEAD, untracked files too"},
		{Value: "staged", Detail: "what git add has staged"},
		{Value: "branch", Detail: "the branch against " + core.DefaultBranch(c.Main)},
	}
	log, _ := core.Run(c.Worktree, "git", "log", "-15", "--format=%h%x09%s")
	for _, l := range strings.Split(log, "\n") {
		if sha, subject, ok := strings.Cut(l, "\t"); ok {
			out = append(out, Candidate{Value: sha, Detail: subject})
		}
	}
	return out, nil
}

// markdownCandidates are the worktree's Markdown files, tracked or new, the latest changed first.
func markdownCandidates(c *Ctx, _ Arg) ([]Candidate, error) {
	list, err := core.Run(c.Worktree, "git", "ls-files", "-co", "--exclude-standard", "--", "*.md")
	if err != nil {
		return nil, nil
	}
	type file struct {
		path string
		mod  time.Time
	}
	var files []file
	for _, p := range strings.Split(list, "\n") {
		if info, err := os.Stat(filepath.Join(c.Worktree, p)); p != "" && err == nil {
			files = append(files, file{p, info.ModTime()})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	var out []Candidate
	for _, f := range files[:min(len(files), 50)] {
		rel, err := filepath.Rel(c.Dir, filepath.Join(c.Worktree, f.path))
		if err != nil {
			rel = f.path
		}
		out = append(out, Candidate{Value: rel})
	}
	return out, nil
}

func diffShow(c *Ctx, s *Step) (any, error) {
	return asViewer(c, s, func(o review.Options) (ShowResult, error) {
		if !c.Repo {
			return ShowResult{}, fmt.Errorf("%s is in no git repository", core.ShortPath(c.Dir))
		}
		scope, err := review.ParseScope(c.Worktree, s.Str("scope"))
		if err != nil {
			return ShowResult{}, err
		}
		if !runsHere(c, s) {
			empty, err := review.Empty(c.Worktree, scope)
			if err != nil {
				return ShowResult{}, err
			}
			if empty {
				return ShowResult{}, fmt.Errorf("the diff is empty (%s)", scope)
			}
		}
		return show(c, s, "diff", []string{"diff", "show", s.Str("scope")}, func() (review.Result, error) {
			return review.Diff(c.Worktree, scope, o)
		})
	})
}

func docShow(c *Ctx, s *Step) (any, error) {
	return asViewer(c, s, func(o review.Options) (ShowResult, error) {
		name := s.Str("file")
		file := core.ExpandHome(name)
		if !filepath.IsAbs(file) {
			file = filepath.Join(c.Dir, file)
		}
		if info, err := os.Stat(file); err != nil || info.IsDir() {
			return ShowResult{}, fmt.Errorf("no file %s", name)
		}
		if rel, err := filepath.Rel(c.Dir, file); err == nil && !strings.HasPrefix(rel, "..") {
			name = rel // comments cite it as the agent would: from where it works
		} else {
			name = core.ShortPath(file)
		}
		return show(c, s, "doc: "+filepath.Base(file), []string{"doc", "show", file}, func() (review.Result, error) {
			return review.Doc(file, name, o)
		})
	})
}

// ShowResult is what diff show and doc show report: the review's result, or where it is being shown.
type ShowResult struct {
	review.Result
	Shown string `json:"shown,omitempty"` // the pane or tab it was opened in, when nobody waits for it
}

func (r ShowResult) Text() string {
	if r.Shown != "" {
		return "shown in " + r.Shown
	}
	return r.Result.Text()
}

func (r ShowResult) MarshalJSON() ([]byte, error) {
	if r.Shown != "" {
		return json.Marshal(map[string]string{"shown": r.Shown})
	}
	return json.Marshal(r.Result)
}

// runsHere reports whether the viewer runs in this terminal: --here, or a person at a plain terminal.
func runsHere(c *Ctx, s *Step) bool {
	return s.Bool("here") || (!host.IsApp(c.Host) && c.Interactive)
}

// asViewer runs a show step. In the viewer of a review someone waits for (--here --result), it claims the result
// file before anything else and writes the result on every way out, the error it failed with included, so the
// waiter never has to guess. The options it hands run say whether comments are taken and whether the waiter left.
func asViewer(c *Ctx, s *Step, run func(o review.Options) (ShowResult, error)) (any, error) {
	file := s.Str("result")
	o := review.Options{Review: s.Bool("wait") || file != ""}
	if file == "" || !runsHere(c, s) {
		res, err := run(o)
		if err != nil {
			return nil, err
		}
		return res, nil
	}
	v, err := claim(file)
	if err != nil {
		return nil, err
	}
	o.Abandoned = v.abandoned
	res, err := run(o)
	if werr := v.end(res.Result, err); err == nil && werr != nil {
		err = werr
	}
	if err != nil {
		return nil, err
	}
	return res, nil
}

// show runs the viewer here (see runsHere), or opens it beside this terminal by running pal with words there, and
// with --wait waits for its result.
func show(c *Ctx, s *Step, label string, words []string, view func() (review.Result, error)) (ShowResult, error) {
	wait := s.Bool("wait")
	var timeout time.Duration
	if s.Str("timeout") != "" {
		var err error
		if timeout, err = s.Seconds("timeout"); err != nil {
			return ShowResult{}, err
		}
	}
	if runsHere(c, s) {
		if !c.Interactive {
			return ShowResult{}, fmt.Errorf("--here needs a terminal")
		}
		res, err := view()
		return ShowResult{Result: res}, err
	}

	beside, err := host.BesideFor(c.Host)
	if err != nil {
		return ShowResult{}, fmt.Errorf("%v: run it at a terminal", err)
	}
	self, err := os.Executable()
	if err != nil {
		return ShowResult{}, err
	}
	argv := append([]string{self, "-C", c.Dir}, words...)
	argv = append(argv, "--here")
	var w *waiting
	if wait {
		if w, err = startWaiting(reviewsDir()); err != nil {
			return ShowResult{}, err
		}
		argv = guard(w.file, append(argv, "--result", w.file))
	}
	if err := beside.Beside(label, c.Worktree, argv); err != nil {
		if w != nil {
			w.stop()
		}
		return ShowResult{}, err
	}
	if !wait {
		return ShowResult{Shown: c.Host.Name() + " (" + label + ")"}, nil
	}
	c.progress("waiting for the review of " + strings.TrimPrefix(label, "doc: "))
	res, err := w.await(timeout)
	return ShowResult{Result: res}, err
}
