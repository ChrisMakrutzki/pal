package pal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
