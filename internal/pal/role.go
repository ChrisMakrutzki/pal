package pal

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

// Role is a role file: Markdown whose frontmatter gives defaults for the agent, and whose body pal appends to the
// agent's system prompt. The name is the file's without .md.
type Role struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Agent       string `json:"agent,omitempty"` // one of host.KnownAgents
	Model       string `json:"model,omitempty"`
	Where       string `json:"where,omitempty"` // worktree, here, or a directory (absolute or ~/…)
	File        string `json:"file"`            // the file it was read from
	Body        string `json:"-"`
}

func init() {
	primitives["role.list"] = Primitive{Name: "role.list", Shows: true, Reads: true, Run: roleList,
		Description: "the role files (the user's, and the project's, which replace the user's of the same name): name, agent, model, where, description"}
}

// roleDirs are where role files live: the user's folder, then the project's (in the main checkout, which every
// worktree links to) inside a repository.
func (c *Ctx) roleDirs() []string { return roleDirs(c.Main, c.Repo) }

// roleDirs are where role files live for the main checkout main: the user's folder, then, when repo is set, the
// project's in main.
func roleDirs(main string, repo bool) []string {
	dirs := []string{filepath.Join(filepath.Dir(UserDir()), "roles")}
	if repo {
		dirs = append(dirs, filepath.Join(main, core.ConfigDir, "roles"))
	}
	return dirs
}

// roleFiles maps each role's name to its file, a project's replacing the user's of the same name. Missing folders
// have no roles.
func (c *Ctx) roleFiles() map[string]string { return roleFiles(c.Main, c.Repo) }

// roleFiles is Ctx.roleFiles for the main checkout main (with repo unset, only the user's).
func roleFiles(main string, repo bool) map[string]string {
	out := map[string]string{}
	for _, dir := range roleDirs(main, repo) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name, ok := strings.CutSuffix(e.Name(), ".md")
			if !ok || name == "" || e.IsDir() {
				continue
			}
			out[name] = filepath.Join(dir, e.Name())
		}
	}
	return out
}

// findRole is the role name, read from its file; no other role file is read.
func (c *Ctx) findRole(name string) (Role, error) { return findRole(c.Main, c.Repo, name) }

// findRole is Ctx.findRole for the main checkout main (with repo unset, only the user's roles).
func findRole(main string, repo bool, name string) (Role, error) {
	f, ok := roleFiles(main, repo)[name]
	if !ok {
		var dirs []string
		for _, d := range roleDirs(main, repo) {
			dirs = append(dirs, core.ShortPath(d))
		}
		return Role{}, fmt.Errorf("no role %s: roles are in %s", name, strings.Join(dirs, " and "))
	}
	return readRole(name, f)
}

// roles are every role, sorted by name; the first file that fails to read fails them all.
func (c *Ctx) roles() ([]Role, error) {
	files := c.roleFiles()
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []Role
	for _, n := range names {
		r, err := readRole(n, files[n])
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Roles are the roles that read, sorted by name; a file that fails to read or parse is left out (role list reports
// it).
func (c *Ctx) Roles() []Role {
	files := c.roleFiles()
	var out []Role
	for n, f := range files {
		if r, err := readRole(n, f); err == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// NeedsTarget reports whether the role's agent needs a target to open for (where is worktree, or not given), rather
// than opening where the role says.
func (r Role) NeedsTarget() bool { return r.Where == "" || r.Where == "worktree" }

func readRole(name, file string) (Role, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return Role{}, err
	}
	return parseRole(name, file, string(b))
}

// parseRole reads a role file: an optional frontmatter of key: value lines between a first line --- and the next
// ---, then the body. Errors name the file (and the key).
func parseRole(name, file, text string) (Role, error) {
	r := Role{Name: name, File: file}
	shown := core.ShortPath(file)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	body := lines
	if strings.TrimSpace(lines[0]) == "---" {
		end := slices.IndexFunc(lines[1:], func(l string) bool { return strings.TrimSpace(l) == "---" })
		if end < 0 {
			return Role{}, fmt.Errorf("%s: frontmatter has no closing ---", shown)
		}
		for _, l := range lines[1 : end+1] {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			key, val, ok := strings.Cut(l, ":")
			key = strings.TrimSpace(key)
			if !ok || key == "" {
				return Role{}, fmt.Errorf("%s: %q is not key: value", shown, l)
			}
			val, err := frontmatterValue(strings.TrimSpace(val))
			if err != nil {
				return Role{}, fmt.Errorf("%s: %s: %v", shown, key, err)
			}
			switch key {
			case "description":
				r.Description = val
			case "agent":
				if val != "" && !slices.Contains(host.KnownAgents, val) {
					return Role{}, fmt.Errorf("%s: agent %q: one of %s", shown, val, strings.Join(host.KnownAgents, ", "))
				}
				r.Agent = val
			case "model":
				r.Model = val
			case "where":
				if val != "" && val != "worktree" && val != "here" && val != "~" && !strings.HasPrefix(val, "~/") && !filepath.IsAbs(val) {
					return Role{}, fmt.Errorf("%s: where %q: worktree, here, or a directory written absolute or ~/…", shown, val)
				}
				r.Where = val
			default:
				return Role{}, fmt.Errorf("%s: unknown key %q", shown, key)
			}
		}
		body = lines[end+2:]
	}
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	r.Body = strings.Join(body, "\n")
	return r, nil
}

// frontmatterValue is the value of a frontmatter line from raw, the trimmed text after its key's colon. A quoted
// value ("…" or '…') is the text up to the last same quote that only a # comment or nothing follows, taken verbatim.
// An unquoted value ends at a # after whitespace; one that starts with # is only a comment (empty) when whitespace
// or nothing follows the #, else an error.
func frontmatterValue(raw string) (string, error) {
	if raw != "" && (raw[0] == '"' || raw[0] == '\'') {
		for i := len(raw) - 1; i > 0; i-- {
			if raw[i] != raw[0] {
				continue
			}
			if rest := strings.TrimSpace(raw[i+1:]); rest == "" || strings.HasPrefix(rest, "#") {
				return raw[1:i], nil
			}
		}
		return "", fmt.Errorf("%s has no closing %c", raw, raw[0])
	}
	if strings.HasPrefix(raw, "#") {
		if len(raw) == 1 || unicode.IsSpace(rune(raw[1])) {
			return "", nil
		}
		return "", fmt.Errorf("value %q starts with #: quote it", raw)
	}
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && unicode.IsSpace(rune(raw[i-1])) {
			return strings.TrimSpace(raw[:i]), nil
		}
	}
	return raw, nil
}

// promptFile is where the role's body is kept for the agent to read: its name and a hash of the body, so a launch
// of another same-named role's body doesn't replace it while an agent reads it.
func (r Role) promptFile() string {
	sum := sha256.Sum256([]byte(r.Body))
	return core.StatePath("wtspace", "roles", r.Name+"-"+hex.EncodeToString(sum[:4])+".md")
}

// writePromptFile writes the body to promptFile and returns its path.
func (r Role) writePromptFile() (string, error) {
	f := r.promptFile()
	return f, core.WriteFile(f, []byte(r.Body))
}

// restartRoleFile is the prompt file of the role name as it is now, for a claude restarted in cwd: the role is found
// as space new --role finds it, in the user's folder and the project's of cwd's main checkout, and its body written
// to its prompt file.
func restartRoleFile(name, cwd string) (string, error) {
	main, repo := "", false
	if cwd != "" {
		_, main, repo = core.Locate(cwd)
	}
	r, err := findRole(main, repo, name)
	if err != nil {
		return "", err
	}
	return r.writePromptFile()
}

// RoleList is what role.list reports.
type RoleList []Role

func (l RoleList) Text() string {
	if len(l) == 0 {
		return "no roles"
	}
	return table(func(w *tabwriter.Writer) {
		for _, r := range l {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Agent, r.Model, r.Where, r.Description)
		}
	})
}

func roleList(c *Ctx, s *Step) (any, error) {
	rs, err := c.roles()
	if err != nil {
		return nil, err
	}
	return append(RoleList{}, rs...), nil
}
