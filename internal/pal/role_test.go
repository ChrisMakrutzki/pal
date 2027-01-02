package pal

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/host"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// userRoles points the user's config and pal's state at temporary folders and returns the user's roles folder.
func userRoles(t *testing.T) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	return filepath.Join(cfg, "pal", "roles")
}

func TestParseRole(t *testing.T) {
	r, err := parseRole("rev", "/r/rev.md", `---
# a comment line
description: "reviews, not builds"   # why
agent: claude        # optional default agent
model: 'opus'

where: ~/Projects
---


Text appended.
Second line.
`)
	if err != nil {
		t.Fatal(err)
	}
	want := Role{Name: "rev", File: "/r/rev.md", Description: "reviews, not builds", Agent: "claude", Model: "opus",
		Where: "~/Projects", Body: "Text appended.\nSecond line.\n"}
	if r != want {
		t.Errorf("got %+v, want %+v", r, want)
	}
	if r, err := parseRole("p", "/r/p.md", "Only a body.\n---\nstill body"); err != nil || r != (Role{Name: "p", File: "/r/p.md", Body: "Only a body.\n---\nstill body"}) {
		t.Errorf("no frontmatter: %+v, %v", r, err)
	}
	if r, err := parseRole("e", "/r/e.md", "---\nagent:\nmodel: # none\nwhere: ''\n---\n"); err != nil || r != (Role{Name: "e", File: "/r/e.md"}) {
		t.Errorf("empty values: %+v, %v", r, err)
	}
	for _, c := range []struct {
		line, want string
		errs       []string // what the error names, when the line is one
	}{
		{line: `description: "reviews #2 PRs"`, want: "reviews #2 PRs"},
		{line: `description: "reviews #2 PRs"   # why`, want: "reviews #2 PRs"},
		{line: `description: 'a # b'`, want: "a # b"},
		{line: `description: "x"# c`, want: "x"},
		{line: `description: 'it's fine'`, want: "it's fine"},
		{line: `description: ""`, want: ""},
		{line: `description: plain value # comment`, want: "plain value"},
		{line: `description: plain #tag`, want: "plain"},
		{line: `description: a#b`, want: "a#b"},
		{line: `description: #`, want: ""},
		{line: `description: #1 fix`, errs: []string{"/r/x.md", "description", "#1 fix", "quote it"}},
		{line: `description: "abc`, errs: []string{"/r/x.md", "description", "no closing"}},
		{line: `description: "a" b`, errs: []string{"/r/x.md", "description", "no closing"}},
		{line: `model: 'a # b`, errs: []string{"/r/x.md", "model", "no closing"}},
	} {
		r, err := parseRole("x", "/r/x.md", "---\n"+c.line+"\n---\n")
		if c.errs == nil {
			if err != nil || r.Description != c.want {
				t.Errorf("%s: %q, %v; want %q", c.line, r.Description, err, c.want)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: no error", c.line)
			continue
		}
		for _, n := range c.errs {
			if !strings.Contains(err.Error(), n) {
				t.Errorf("%s: error %q does not name %s", c.line, err, n)
			}
		}
	}
	for text, names := range map[string][]string{
		"---\nagent: claude\nbody":        {"/r/x.md", "closing ---"},
		"---\nmodle: opus\n---\n":         {"/r/x.md", `unknown key "modle"`},
		"---\njust words\n---\n":          {"/r/x.md", `"just words"`},
		"---\nagent: aider\n---\n":        {"/r/x.md", "agent", "aider"},
		"---\nwhere: projects/x\n---\n":   {"/r/x.md", "where", "projects/x"},
		"---\nwhere: ./here\n---\nbody\n": {"/r/x.md", "where"},
	} {
		_, err := parseRole("x", "/r/x.md", text)
		if err == nil {
			t.Errorf("%q: no error", text)
			continue
		}
		for _, n := range names {
			if !strings.Contains(err.Error(), n) {
				t.Errorf("%q: error %q does not name %s", text, err, n)
			}
		}
	}
	for _, w := range []string{"worktree", "here", "/abs", "~", "~/x"} {
		if _, err := parseRole("x", "/r/x.md", "---\nwhere: "+w+"\n---\n"); err != nil {
			t.Errorf("where %s: %v", w, err)
		}
	}
}

func TestFindRole(t *testing.T) {
	user := userRoles(t)
	c := ctx(t)
	main := t.TempDir()
	c.Repo, c.Main = true, main
	project := filepath.Join(main, ".pal", "roles")
	writeFile(t, filepath.Join(user, "mine.md"), "---\ndescription: the user's\n---\nmine")
	writeFile(t, filepath.Join(user, "both.md"), "---\ndescription: the user's\n---\nuser")
	writeFile(t, filepath.Join(user, "bad.md"), "---\nnope: x\n---\n")
	writeFile(t, filepath.Join(user, "notes.txt"), "not a role")
	writeFile(t, filepath.Join(project, "both.md"), "---\ndescription: the project's\n---\nproject")
	writeFile(t, filepath.Join(project, "theirs.md"), "theirs")
	for name, body := range map[string]string{"mine": "mine", "both": "project", "theirs": "theirs"} {
		if r, err := c.findRole(name); err != nil || r.Body != body {
			t.Errorf("%s: %+v, %v; want body %q", name, r, err, body)
		}
	}
	if _, err := c.findRole("notes"); err == nil || !strings.Contains(err.Error(), "no role notes") || !strings.Contains(err.Error(), "roles are in") {
		t.Errorf("missing role: %v", err)
	}
	if _, err := c.findRole("bad"); err == nil || !strings.Contains(err.Error(), `unknown key "nope"`) {
		t.Errorf("bad role: %v", err)
	}
	if _, err := roleList(c, nil); err == nil || !strings.Contains(err.Error(), "bad.md") {
		t.Errorf("role.list with a bad file: %v", err)
	}
	cands, err := Complete(c, Arg{Complete: "role"})
	if err != nil || len(cands) != 3 || cands[0] != (Candidate{Value: "both", Detail: "the project's"}) || cands[2].Value != "theirs" {
		t.Errorf("completion: %+v, %v", cands, err)
	}

	os.Remove(filepath.Join(user, "bad.md"))
	res, err := roleList(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := res.(RoleList)
	if len(l) != 3 || l[0].Name != "both" || l[0].File != filepath.Join(project, "both.md") || l[1].Name != "mine" {
		t.Errorf("role.list: %+v", l)
	}
	if got := strings.Split(l.Text(), "\n"); len(got) != 3 || !strings.HasPrefix(got[0], "both") || !strings.HasSuffix(got[0], "the project's") {
		t.Errorf("text: %q", got)
	}
	b, _ := json.Marshal(l)
	if !strings.Contains(string(b), `{"name":"both","description":"the project's","file":"`+filepath.Join(project, "both.md")+`"}`) {
		t.Errorf("json: %s", b)
	}

	c.Repo = false // outside a repository only the user's
	if _, err := c.findRole("theirs"); err == nil {
		t.Error("found a project role outside the repository")
	}
	userRoles(t)
	res, err = roleList(c, nil)
	if b, _ := json.Marshal(res); err != nil || string(b) != "[]" {
		t.Errorf("no roles: %s, %v", b, err)
	}
}

func TestRolePromptFile(t *testing.T) {
	userRoles(t)
	r := Role{Name: "rev", Body: "review it\n"}
	f, err := r.writePromptFile()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(f); err != nil || string(b) != r.Body || !strings.HasPrefix(filepath.Base(f), "rev-") {
		t.Errorf("%s: %q, %v", f, b, err)
	}
	if r.promptFile() != f || (Role{Name: "rev", Body: "other"}).promptFile() == f {
		t.Error("the same body should keep its path, another body get another")
	}
}

// A restarted claude's role is found by name for its cwd as it is now, its prompt file written and returned.
func TestRestartRoleFile(t *testing.T) {
	user := userRoles(t)
	writeFile(t, filepath.Join(user, "rev.md"), "---\ndescription: x\n---\nreview it\n")
	writeFile(t, filepath.Join(user, "both.md"), "user's")
	root := t.TempDir()
	main, wt := filepath.Join(root, "main"), filepath.Join(root, "wt")
	git(t, root, "init", "-q", main)
	git(t, main, "commit", "-q", "--allow-empty", "-m", "base")
	git(t, main, "worktree", "add", "-q", "-b", "wt", wt)
	writeFile(t, filepath.Join(main, ".pal", "roles", "both.md"), "project's")
	for _, c := range []struct{ name, cwd, body string }{
		{"rev", wt, "review it\n"},
		{"rev", root, "review it\n"}, // outside a repository
		{"both", wt, "project's"},
		{"both", root, "user's"},
	} {
		f, err := restartRoleFile(c.name, c.cwd)
		if err != nil {
			t.Errorf("%s in %s: %v", c.name, c.cwd, err)
			continue
		}
		b, _ := os.ReadFile(f)
		if dir := filepath.Join(os.Getenv("XDG_STATE_HOME"), "wtspace", "roles"); filepath.Dir(f) != dir || string(b) != c.body {
			t.Errorf("%s in %s: %s: %q, want in %s: %q", c.name, c.cwd, f, b, dir, c.body)
		}
	}
	if _, err := restartRoleFile("gone", wt); err == nil || !strings.Contains(err.Error(), "no role gone: roles are in") {
		t.Errorf("missing role: %v", err)
	}
}

// The example role file reads.
func TestExampleRoles(t *testing.T) {
	files, _ := filepath.Glob("../../examples/roles/*.md")
	if len(files) == 0 {
		t.Fatal("no example roles")
	}
	for _, f := range files {
		if _, err := readRole(strings.TrimSuffix(filepath.Base(f), ".md"), f); err != nil {
			t.Error(err)
		}
	}
}

// --agent offers <agent>@<role> for each installed agent that takes a role, after the agents.
func TestAgentRoleCandidates(t *testing.T) {
	fakeAgents(t, "claude", "codex")
	roles := userRoles(t)
	c := ctx(t)
	agent := Arg{Complete: "agentcli"}
	if cands, err := Complete(c, agent); err != nil || !reflect.DeepEqual(cands, []Candidate{{Value: "claude"}, {Value: "codex"}}) {
		t.Errorf("no roles: %+v, %v", cands, err)
	}
	writeFile(t, filepath.Join(roles, "reviewer.md"), "---\ndescription: reviews\n---\nx")
	writeFile(t, filepath.Join(roles, "foreman.md"), "---\ndescription: steers\n---\nx")
	writeFile(t, filepath.Join(roles, "broken.md"), "---\nnope: x\n---\n")
	want := []Candidate{{Value: "claude"}, {Value: "codex"}, {Value: "claude@foreman", Detail: "steers"}, {Value: "claude@reviewer", Detail: "reviews"}}
	if cands, err := Complete(c, agent); err != nil || !reflect.DeepEqual(cands, want) {
		t.Errorf("roles: %+v, %v; want %+v", cands, err, want)
	}
	fakeAgents(t, "codex", "pi") // no agent that takes a role
	if cands, err := Complete(c, agent); err != nil || !reflect.DeepEqual(cands, []Candidate{{Value: "codex"}, {Value: "pi"}}) {
		t.Errorf("without claude: %+v, %v", cands, err)
	}
}

// --agent <agent>@<role> is --agent <agent> --role <role>.
func TestBindAgentRole(t *testing.T) {
	fakeAgents(t, "claude", "codex")
	writeFile(t, filepath.Join(userRoles(t), "reviewer.md"), "---\nwhere: here\n---\nx")
	for _, name := range []string{"space open", "space new"} {
		cmd := find(t, name)
		for _, tc := range []struct {
			args        []string
			agent, role string
		}{
			{[]string{"--agent", "claude@foreman"}, "claude", "foreman"},
			{[]string{"--agent", "claude@foreman --verbose"}, "claude --verbose", "foreman"},
			{[]string{"--agent=claude@foreman", "--role", "foreman"}, "claude", "foreman"},
			{[]string{"--role", "foreman", "--agent", "claude@foreman"}, "claude", "foreman"},
		} {
			v, err := cmd.Bind(tc.args, nil)
			if err != nil || v.Named["agent"] != tc.agent || v.Named["role"] != tc.role {
				t.Errorf("%s %q: agent %q, role %q, %v", name, tc.args, v.Named["agent"], v.Named["role"], err)
			}
		}
		for args, want := range map[string]string{
			"--agent claude@foreman --role reviewer": "conflict",
			"--agent @foreman":                       "<agent>@<role>",
			"--agent claude@":                        "<agent>@<role>",
			"--agent codex@reviewer":                 "--role reviewer: role needs claude for now (codex has none)",
			"--agent pi@reviewer":                    "must be an installed agent",
		} {
			var ue *UsageError
			if _, err := cmd.Bind(strings.Fields(args), nil); !errors.As(err, &ue) || !strings.Contains(err.Error(), want) {
				t.Errorf("%s %s: %v; want a usage error with %q", name, args, err, want)
			}
		}
	}

	// an unknown role: the step's own error, and nothing opens
	c := ctx(t)
	f := &openFake{}
	c.Host = f
	cmd := find(t, "space open")
	v, err := cmd.Bind([]string{"--agent", "claude@nope"}, c.Vars)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Run(c, cmd, v, nopReporter{}); err == nil || !strings.Contains(err.Error(), "no role nope") || len(f.created)+len(f.tabs) != 0 {
		t.Errorf("unknown role: %v; made %+v, tabs %q", err, f.created, f.tabs)
	}

	// a command with an agentcli argument and no role
	own := &Command{Name: "mine", Steps: []string{"sh true"}, Args: []Arg{{Name: "agent", Flag: true, Complete: "agentcli", Command: true}}}
	var ue *UsageError
	if _, err := own.Bind([]string{"--agent", "claude@reviewer"}, nil); !errors.As(err, &ue) || !strings.Contains(err.Error(), "no --role") {
		t.Errorf("no role flag: %v", err)
	}
}

// space open --agent claude@<role> opens what space open --role <role> opens.
func TestSpaceOpenAgentRole(t *testing.T) {
	fakeAgents(t, "claude")
	roles := userRoles(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(roles, "foreman.md"), "---\nmodel: opus\nwhere: "+dir+"\n---\nSteer.\n")
	cmd := find(t, "space open")
	open := func(args ...string) host.Spec {
		t.Helper()
		c := ctx(t)
		f := &openFake{}
		c.Host = f
		v, err := cmd.Bind(args, c.Vars)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Run(c, cmd, v, nopReporter{}); err != nil || len(f.created) != 1 {
			t.Fatalf("%q: %v, made %+v", args, err, f.created)
		}
		return f.created[0]
	}
	want := open("--role", "foreman")
	got := open("--agent", "claude@foreman")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("claude@foreman: %+v\nwant %+v", got, want)
	}
	if want.Dir != dir || want.Tabs[0].Name != "foreman" || want.Env["PAL_ROLE"] != "foreman" ||
		!strings.HasPrefix(strings.Join(want.Agent, " "), "claude --model opus --append-system-prompt-file ") {
		t.Errorf("--role foreman: %+v", want)
	}
}
