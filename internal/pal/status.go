package pal

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/run"
)

// Status is where the current worktree stands: its branch against the default one, its PR, and what runs in it.
type Status struct {
	Worktree string     `json:"worktree"`
	Branch   string     `json:"branch,omitempty"`
	Base     string     `json:"base,omitempty"`   // what ahead and behind count against, e.g. origin/main
	Changed  int        `json:"changed"`          // files with uncommitted changes, untracked ones included
	Ahead    int        `json:"ahead"`            // commits on the branch not on Base
	Behind   int        `json:"behind"`           // commits on Base not on the branch
	PR       *PRStatus  `json:"pr,omitempty"`     // the branch's PR, when it has one
	Runs     []RunState `json:"runs,omitempty"`   // run configurations running from this worktree
	Errors   []string   `json:"errors,omitempty"` // parts that couldn't be found out (GitHub, the app, the run configurations)
}

// PRStatus is a PR as status shows it.
type PRStatus struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	State  string `json:"state"`            // open, draft, merged or closed
	Review string `json:"review,omitempty"` // approved, changes requested or review required
	Checks string `json:"checks,omitempty"` // passing, failing or pending; "" without checks
}

func (r Status) Text() string {
	return table(func(w *tabwriter.Writer) {
		br := r.Branch
		if br == "" {
			br = "(detached)"
		}
		fmt.Fprintf(w, "worktree\t%s\n", core.ShortPath(r.Worktree))
		fmt.Fprintf(w, "branch\t%s\n", br)
		if r.Base != "" {
			fmt.Fprintf(w, "commits\t%d ahead, %d behind %s\n", r.Ahead, r.Behind, r.Base)
		}
		if r.Changed == 1 {
			fmt.Fprintln(w, "changes\t1 file")
		} else {
			fmt.Fprintf(w, "changes\t%d files\n", r.Changed)
		}
		if p := r.PR; p != nil {
			fmt.Fprintf(w, "pr\t#%d %s (%s)\n", p.Number, p.Title, p.State)
			if p.Checks != "" {
				fmt.Fprintf(w, "checks\t%s\n", p.Checks)
			}
			if p.Review != "" {
				fmt.Fprintf(w, "review\t%s\n", p.Review)
			}
			fmt.Fprintf(w, "\t%s\n", p.URL)
		}
		for _, x := range r.Runs {
			port := ""
			if x.Port > 0 {
				port = fmt.Sprintf(" :%d", x.Port)
			}
			fmt.Fprintf(w, "running\t%s%s\n", x.Name, port)
		}
		for _, e := range r.Errors {
			fmt.Fprintf(w, "unknown\t%s\n", e)
		}
	})
}

// GetStatus finds out the worktree's status; GitHub and the app are asked at the same time, and a part that fails
// is left out and named in Errors.
func GetStatus(c *Ctx) (Status, error) {
	st := Status{Worktree: c.Worktree, Branch: c.Vars["BRANCH"]}
	if !c.Repo {
		return st, fmt.Errorf("%s is not in a git repository", core.ShortPath(c.Dir))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	fail := func(what string, err error) {
		mu.Lock()
		st.Errors = append(st.Errors, what+": "+err.Error())
		mu.Unlock()
	}
	wg.Add(3)
	go func() {
		defer wg.Done()
		if out, err := core.Run(c.Worktree, "git", "status", "--porcelain"); err == nil && out != "" {
			st.Changed = len(strings.Split(out, "\n"))
		}
		def := core.DefaultBranch(c.Main)
		st.Base = "origin/" + def
		if _, err := core.Run(c.Worktree, "git", "rev-parse", "--verify", "-q", st.Base); err != nil {
			st.Base = def
		}
		if st.Base == st.Branch { // the default branch, with no origin to compare to
			st.Base = ""
			return
		}
		if out, err := core.Run(c.Worktree, "git", "rev-list", "--left-right", "--count", st.Base+"...HEAD"); err == nil {
			if f := strings.Fields(out); len(f) == 2 {
				st.Behind, _ = strconv.Atoi(f[0])
				st.Ahead, _ = strconv.Atoi(f[1])
			}
		}
	}()
	go func() {
		defer wg.Done()
		if st.Branch == "" || !core.IsGitHub(c.Main) {
			return
		}
		pr, err := branchPR(c.Worktree)
		if err != nil {
			fail("pr", err)
			return
		}
		st.PR = pr
	}()
	go func() {
		defer wg.Done()
		cfgs, err := c.runs()
		if err != nil {
			fail("runs", err)
			return
		}
		var runs []RunState
		for _, cfg := range cfgs {
			on, err := run.Running(cfgs, cfg, c.Worktree)
			if err != nil { // the look is per worktree: one error stands for all configurations
				fail("runs", err)
				return
			}
			if on {
				runs = append(runs, RunState{cfg, true, run.PortIn(cfg, c.Worktree), ""})
			}
		}
		mu.Lock()
		st.Runs = runs
		mu.Unlock()
	}()
	wg.Wait()
	return st, nil
}

// branchPR is the PR of the branch checked out in dir; nil when it has none.
func branchPR(dir string) (*PRStatus, error) {
	out, err := core.Run(dir, "gh", "pr", "view", "--json", "number,title,url,state,isDraft,reviewDecision,statusCheckRollup")
	if err != nil {
		if strings.Contains(err.Error(), "no pull requests found") {
			return nil, nil
		}
		return nil, err
	}
	var r struct {
		Number         int    `json:"number"`
		Title          string `json:"title"`
		URL            string `json:"url"`
		State          string `json:"state"`
		IsDraft        bool   `json:"isDraft"`
		ReviewDecision string `json:"reviewDecision"`
		Checks         []struct {
			Status     string `json:"status"`     // check runs: QUEUED, IN_PROGRESS, COMPLETED
			Conclusion string `json:"conclusion"` // check runs: SUCCESS, FAILURE, NEUTRAL, SKIPPED, …
			State      string `json:"state"`      // status contexts: SUCCESS, PENDING, FAILURE, ERROR
		} `json:"statusCheckRollup"`
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		return nil, err
	}
	pr := &PRStatus{Number: r.Number, Title: r.Title, URL: r.URL, State: strings.ToLower(r.State)}
	if r.IsDraft && pr.State == "open" {
		pr.State = "draft"
	}
	pr.Review = strings.ToLower(strings.ReplaceAll(r.ReviewDecision, "_", " "))
	failing, pending := false, false
	for _, ch := range r.Checks {
		v := ch.Conclusion
		if ch.State != "" {
			v = ch.State
		}
		switch {
		case ch.Status != "" && ch.Status != "COMPLETED", v == "PENDING", v == "EXPECTED":
			pending = true
		case v == "FAILURE", v == "ERROR", v == "TIMED_OUT", v == "CANCELLED", v == "ACTION_REQUIRED", v == "STARTUP_FAILURE":
			failing = true
		}
	}
	switch {
	case failing:
		pr.Checks = "failing"
	case pending:
		pr.Checks = "pending"
	case len(r.Checks) > 0:
		pr.Checks = "passing"
	}
	return pr, nil
}

// Short is the status on one line, for the prompt's header: branch, changes, commits, PR, and runs.
func (s Status) Short() []StatusPart {
	var out []StatusPart
	add := func(text, tone string) { out = append(out, StatusPart{Text: text, Tone: tone}) }
	if s.Branch != "" {
		add(s.Branch, "")
	} else {
		add("detached", "warn")
	}
	if s.Changed > 0 {
		add(fmt.Sprintf("%d changed", s.Changed), "warn")
	}
	if s.Ahead > 0 {
		add(fmt.Sprintf("+%d", s.Ahead), "good")
	}
	if s.Behind > 0 {
		add(fmt.Sprintf("-%d", s.Behind), "bad")
		out[len(out)-1].Join = s.Ahead > 0
	}
	if p := s.PR; p != nil {
		tone := ""
		switch p.Checks {
		case "failing":
			tone = "bad"
		case "passing":
			tone = "good"
		}
		t := fmt.Sprintf("#%d %s", p.Number, p.State)
		if p.Checks != "" {
			t += " · checks " + p.Checks
		}
		if p.Review != "" && p.State != "merged" && p.State != "closed" {
			t += " · " + p.Review
		}
		add(t, tone)
	}
	for _, r := range s.Runs {
		t := r.Name
		if r.Port > 0 {
			t += fmt.Sprintf(" :%d", r.Port)
		}
		add(t, "good")
	}
	return out
}

// StatusPart is a piece of the one-line status; Tone is "", good, warn or bad. Join: it goes with the part before,
// after a space instead of a separator (+2 -5).
type StatusPart struct {
	Text, Tone string
	Join       bool
}
