// Package core finds what a space can be made for (PRs, issues, branches, worktrees, projects) and makes the
// worktree for it with worktrunk. It knows nothing about the terminal app the space opens in.
package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
)

// Run runs name in dir and returns its trimmed stdout, or an error carrying the last line of its stderr.
func Run(dir string, name string, args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), lastLine(stderr.String(), err))
	}
	return strings.TrimSpace(string(b)), nil
}

func lastLine(s string, err error) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if l := lines[len(lines)-1]; l != "" {
		return l
	}
	return err.Error()
}

// gh runs the GitHub CLI in dir and decodes its JSON output.
func gh(dir string, out any, args ...string) error {
	s, err := Run(dir, "gh", args...)
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(s), out)
}

// Locate finds where dir is in one git call: the top of its worktree and the main checkout of its repository; ok is
// false outside a repository, and both are dir.
func Locate(dir string) (worktree, main string, ok bool) {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir").Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(lines) != 2 {
		return dir, dir, false
	}
	worktree, main = lines[0], lines[0]
	if filepath.Base(lines[1]) == ".git" {
		main = filepath.Dir(lines[1])
	}
	return worktree, main, true
}

// ProjectRoot is the main checkout of dir's repository, or dir when it is not in one.
func ProjectRoot(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err == nil {
		if common := strings.TrimSpace(string(out)); filepath.Base(common) == ".git" {
			return filepath.Dir(common)
		}
	}
	return dir
}

// IsRepo reports whether dir is inside a git repository.
func IsRepo(dir string) bool {
	_, err := Run(dir, "git", "rev-parse", "--git-dir")
	return err == nil
}

// defaultBranch is origin's, else a local main or master, else the branch the main checkout is on.
func defaultBranch(main string) string {
	if out, err := Run(main, "git", "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		return strings.TrimPrefix(out, "origin/")
	}
	for _, b := range []string{"main", "master"} {
		if _, err := Run(main, "git", "rev-parse", "--verify", "-q", "refs/heads/"+b); err == nil {
			return b
		}
	}
	if out, err := Run(main, "git", "symbolic-ref", "--short", "HEAD"); err == nil {
		return out
	}
	return "main"
}

func hasOrigin(main string) bool {
	_, err := Run(main, "git", "remote", "get-url", "origin")
	return err == nil
}

// isRemote reports whether name is one of main's configured remotes.
func isRemote(main, name string) bool {
	out, err := Run(main, "git", "remote")
	return err == nil && slices.Contains(strings.Fields(out), name)
}

var originRe = regexp.MustCompile(`github\.com[:/]([^/]+)/(.+?)(?:\.git)?$`)

// repoSlug is owner/repo of main's origin.
func repoSlug(main string) (string, error) {
	out, err := Run(main, "git", "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	m := originRe.FindStringSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("origin is not on GitHub: %s", out)
	}
	return m[1] + "/" + m[2], nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug is lowercase kebab, cut to max characters.
func slug(s string, max int) string {
	s = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > max {
		s = strings.Trim(s[:max], "-")
	}
	return s
}

// ConfigDir is the per-project folder, untracked, in the main checkout; each worktree links to it.
const ConfigDir = ".pal"

// Config is <main checkout>/.pal/config.toml:
//
//	issues_repo = "owner/repo"   # where your assigned issues live; default: the repo itself
//
//	[[tabs]]                     # extra tabs of a new space, command optional
//	name = "build"
//	command = "npm run watch"
//
//	[[run]]                      # run configurations (pal run)
//	name = "Staging"
//	command = "npm start"
//	port = 4200                  # or port_file = ".dev-server-port", a file in the worktree holding the port
//
// Commands run with $PAL_MAIN set to the main checkout, for scripts kept in .pal/.
// pal reads its [[commands]] from the same file.
type Config struct {
	IssuesRepo string `toml:"issues_repo"`
	Tabs       []struct {
		Name    string
		Command string
	}
	Run []RunConfig
}

type RunConfig struct {
	Name     string `toml:"name" json:"name"`
	Command  string `toml:"command" json:"command"`
	Port     int    `toml:"port" json:"port,omitempty"`
	PortFile string `toml:"port_file" json:"port_file,omitempty"`
}

// ConfigPath is the config file for dir: its worktree's own when git does not track it, else the main checkout's. ""
// when neither exists.
func ConfigPath(dir string) string {
	worktree, main, _ := Locate(dir)
	return ConfigFile(worktree, main)
}

// ConfigFile is ConfigPath for a worktree and its main checkout that are already known: the worktree's own when git
// does not track it, else the main checkout's. A branch's committed config is never used, so opening an untrusted
// branch doesn't run its commands. A linked worktree is recognised by its git dir as well, so a tracked config is
// ignored in every layout; in a bare or --separate-git-dir repository, where Locate makes a linked worktree its own
// main checkout, there is no separate main checkout to fall back to, so it has no config.
func ConfigFile(worktree, main string) string {
	if worktree != main || isLinked(worktree) {
		f := filepath.Join(worktree, ConfigDir, "config.toml")
		if _, err := os.Stat(f); err == nil && !tracksConfig(worktree) {
			return f
		}
		if worktree == main {
			return ""
		}
	}
	f := filepath.Join(main, ConfigDir, "config.toml")
	if _, err := os.Stat(f); err == nil {
		return f
	}
	return ""
}

// isLinked reports whether git in worktree calls it a linked worktree: its git dir is not the common dir. False when
// git fails.
func isLinked(worktree string) bool {
	out, err := Run(worktree, "git", "rev-parse", "--path-format=absolute", "--git-dir", "--git-common-dir")
	lines := strings.Split(out, "\n")
	if err != nil || len(lines) != 2 {
		return false
	}
	return filepath.Clean(lines[0]) != filepath.Clean(lines[1])
}

// tracksConfig reports whether git in worktree tracks .pal or .pal/config.toml (committed or staged), in any case, as
// a case-insensitive file system checks out .PAL/config.toml where .pal/config.toml is read; true when git fails, so
// an unknown config is never trusted.
func tracksConfig(worktree string) bool {
	out, err := Run(worktree, "git", "ls-files", "--", ":(icase)"+ConfigDir, ":(icase)"+ConfigDir+"/config.toml")
	return err != nil || out != ""
}

// MainExports is the shell prefix that gives a command the main checkout as $PAL_MAIN.
func MainExports(main string) string { return "export PAL_MAIN=" + ShellQuote(main) }

// LoadConfig reads dir's config; a missing one is empty.
func LoadConfig(dir string) (Config, error) { return ReadConfig(ConfigPath(dir)) }

// ReadConfig reads the config file f; "" (none) is empty.
func ReadConfig(f string) (Config, error) {
	var c Config
	if f == "" {
		return c, nil
	}
	if _, err := toml.DecodeFile(f, &c); err != nil {
		return c, fmt.Errorf("%s: %v", ShortPath(f), err)
	}
	return c, nil
}

// IgnoredTables are warnings for the tables of the config file f that pal no longer reads; none when f is "" or
// can't be decoded (ReadConfig reports that).
func IgnoredTables(f string) []string {
	if f == "" {
		return nil
	}
	md, err := toml.DecodeFile(f, &struct{}{})
	if err != nil || !md.IsDefined("sandbox") {
		return nil
	}
	return []string{ShortPath(f) + ": [sandbox] is no longer supported and is ignored: spaces, agents, run configurations and tab commands run on the host"}
}

// ProjectsRoot is where the main checkouts live: $PAL_PROJECTS, else ~/projects. A leading ~ in PAL_PROJECTS is
// expanded, so it can be set in a config that no shell reads.
func ProjectsRoot() string {
	if d := os.Getenv("PAL_PROJECTS"); d != "" {
		return ExpandHome(d)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "projects")
}

// ShellQuote quotes s for sh.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ShellJoin is words as a command line for sh: each quoted, joined by spaces.
func ShellJoin(words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		quoted[i] = ShellQuote(w)
	}
	return strings.Join(quoted, " ")
}

// QuoteIfNeeded is s as one word of a pal line (the prompt, a step as shown), quoted only when Split would
// otherwise read it differently. Text for a real shell takes ShellQuote.
func QuoteIfNeeded(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n'\"\\$") {
		return ShellQuote(s)
	}
	return s
}

// IsGitHub reports whether main's origin is on GitHub.
func IsGitHub(main string) bool {
	_, err := repoSlug(main)
	return err == nil
}

// DefaultBranch is the default branch of main's repository: origin's, else a local main or master.
func DefaultBranch(main string) string { return defaultBranch(main) }

// RepoSlug is owner/repo of main's origin on GitHub.
func RepoSlug(main string) (string, error) { return repoSlug(main) }
