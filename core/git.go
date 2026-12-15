// Package core finds what a space can be made for (PRs, issues, branches, worktrees, projects) and makes the
// worktree for it with worktrunk. It knows nothing about the terminal app the space opens in.
package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

// Run runs name in dir and returns its trimmed stdout, or an error carrying the last line of its stderr. In a
// sandboxed worktree it runs pinned, or is refused (see Command).
func Run(dir string, name string, args ...string) (string, error) {
	var stderr bytes.Buffer
	cmd, done, err := Command(dir, name, args...)
	if err != nil {
		return "", err
	}
	cmd.Stderr = &stderr
	b, err := cmd.Output()
	if derr := done(); err == nil && derr != nil {
		return "", fmt.Errorf("%s %s: %v", name, strings.Join(args, " "), derr)
	}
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
// false outside a repository (or where Command refuses git), and both are dir.
func Locate(dir string) (worktree, main string, ok bool) {
	out, err := gitOutput(dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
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
	out, err := gitOutput(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil {
		if common := strings.TrimSpace(string(out)); filepath.Base(common) == ".git" {
			return filepath.Dir(common)
		}
	}
	return dir
}

// gitOutput is the stdout of git args… run in dir through Command.
func gitOutput(dir string, args ...string) ([]byte, error) {
	cmd, done, err := Command(dir, "git", args...)
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if derr := done(); err == nil {
		err = derr
	}
	return out, err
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

// ConfigDir is the per-project folder, untracked, in the main checkout; each worktree pal makes links to it.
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
//	[sandbox]                    # one Apple container per space, started when it opens (see SandboxConfig)
//	runtime = "apple"
//	image = "ubuntu:24.04"
//
// Commands run with $PAL_MAIN set to the main checkout, for scripts kept in .pal/.
// pal reads its [[commands]] from the same file.
type Config struct {
	IssuesRepo string `toml:"issues_repo"`
	Tabs       []struct {
		Name    string
		Command string
	}
	Run     []RunConfig
	Sandbox *SandboxConfig `toml:"sandbox"` // nil when the table is missing: no sandbox
}

// SandboxConfig is [sandbox]: each space gets its own container, started before the space is made, stopped when it
// closes and deleted with its worktree.
type SandboxConfig struct {
	Runtime string   `toml:"runtime"` // "apple" (the container CLI), the only one for now
	Image   string   `toml:"image"`
	CPUs    int      `toml:"cpus"`   // 0: the runtime's default
	Memory  string   `toml:"memory"` // passed as given, e.g. "8G"; "": the runtime's default
	Env     []string `toml:"env"`    // names of variables passed with their values from pal's environment, when set
	Mounts  []string `toml:"mounts"` // extra host folders (~/… allowed), mounted at the same path
}

type RunConfig struct {
	Name     string `toml:"name" json:"name"`
	Command  string `toml:"command" json:"command"`
	Port     int    `toml:"port" json:"port,omitempty"`
	PortFile string `toml:"port_file" json:"port_file,omitempty"`
}

// ConfigPath is the config file for dir (see ConfigFile); "" when there is none.
func ConfigPath(dir string) (string, error) {
	worktree, main, _ := Locate(dir)
	return ConfigFile(worktree, main)
}

// ConfigFile is ConfigPath for a worktree and its main checkout that are already known: the main checkout's
// .pal/config.toml, "" when it has none. A worktree with its own .pal (see OwnPal) is refused when the main
// checkout's config has [sandbox], as a container could have planted it; otherwise the worktree's own config.toml
// comes first, as long as it has no [sandbox], which is read only from the main checkout. A config that can't be
// read is an error: it may hold [sandbox].
func ConfigFile(worktree, main string) (string, error) {
	mf, mc, err := mainConfig(main)
	if err != nil || !OwnPal(main, worktree) {
		return mf, err
	}
	if mc.Sandbox != nil {
		return "", fmt.Errorf("%s is not a link to %s: in a sandboxed project pal reads its config only from the main checkout; remove it and reopen the space",
			ShortPath(filepath.Join(worktree, ConfigDir)), ShortPath(filepath.Join(main, ConfigDir)))
	}
	if own, err := ownConfig(worktree); own != "" || err != nil {
		return own, err
	}
	return mf, nil
}

// mainConfig is the main checkout's .pal/config.toml and what it holds; "" and an empty config when there is none.
func mainConfig(main string) (string, Config, error) {
	f := filepath.Join(main, ConfigDir, "config.toml")
	if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", Config{}, nil
	}
	c, err := ReadConfig(f)
	if err != nil {
		return "", Config{}, err
	}
	return f, c, nil
}

// ownConfig is the .pal/config.toml of worktree's own .pal, "" when it doesn't exist. One with [sandbox], or one that
// can't be checked or read, is an error: [sandbox] is read only from the main checkout.
func ownConfig(worktree string) (string, error) {
	f := filepath.Join(worktree, ConfigDir, "config.toml")
	if _, err := os.Stat(f); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	c, err := ReadConfig(f)
	if err == nil && c.Sandbox != nil {
		err = fmt.Errorf("%s: [sandbox] is read only from the main checkout's .pal/config.toml", ShortPath(f))
	}
	if err != nil {
		return "", err
	}
	return f, nil
}

// PalLinked reports whether worktree's .pal is a symlink that resolves to where the main checkout's .pal does.
func PalLinked(main, worktree string) bool {
	link := filepath.Join(worktree, ConfigDir)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	shared, err := filepath.EvalSymlinks(filepath.Join(main, ConfigDir))
	return err == nil && target == shared
}

// OwnPal reports whether worktree, not the main checkout, has a .pal that is not the link to the main checkout's
// that pal makes: a folder, a file, a link elsewhere or a dangling one.
func OwnPal(main, worktree string) bool {
	if filepath.Clean(worktree) == filepath.Clean(main) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(worktree, ConfigDir)); err != nil {
		return false
	}
	return !PalLinked(main, worktree)
}

// MainExports is the shell prefix that gives a command the main checkout as $PAL_MAIN.
func MainExports(main string) string { return "export PAL_MAIN=" + ShellQuote(main) }

// LoadConfig reads dir's config (see ConfigFile); a missing one is empty, and so is one ConfigFile refuses.
func LoadConfig(dir string) (Config, error) {
	f, err := ConfigPath(dir)
	if err != nil {
		return Config{}, err
	}
	return ReadConfig(f)
}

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
