package pal

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/skill"
)

// skill install and skill show: the agent skill built into this binary (package skill), so the skill an agent
// reads always matches the commands the binary has.

func init() {
	for _, p := range []Primitive{
		{Name: "skill.install", Run: skillInstall, Preview: skillInstallPreview,
			Description: "install pal's agent skill to ~/.claude/skills/pal, or $CLAUDE_CONFIG_DIR/skills/pal (an existing one is updated; a symlink there is left alone)"},
		{Name: "skill.show", Shows: true, Reads: true, Run: skillShow,
			Description: "print pal's agent skill: SKILL.md, then the files it points to"},
	} {
		primitives[p.Name] = p
	}
}

// skillDir is where Claude Code finds the skill: ~/.claude/skills/pal (or $CLAUDE_CONFIG_DIR/skills/pal).
func skillDir() (string, error) {
	if _, err := os.UserHomeDir(); err != nil && os.Getenv("CLAUDE_CONFIG_DIR") == "" {
		return "", err
	}
	return filepath.Join(core.ClaudeDir(), "skills", "pal"), nil
}

// skillFiles are the skill's file names, SKILL.md first, then the others by name.
func skillFiles() ([]string, error) {
	entries, err := fs.ReadDir(skill.Files, ".")
	if err != nil {
		return nil, err
	}
	names := []string{"SKILL.md"} // ReadDir gives the rest by name
	for _, e := range entries {
		if e.Name() != "SKILL.md" {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// SkillInstalled is what skill.install reports: where the skill went and which files it wrote, or the link it left.
type SkillInstalled struct {
	Dir     string   `json:"dir"`
	Linked  string   `json:"linked,omitempty"`  // the dir is a symlink to here, left as it is
	Wrote   []string `json:"wrote,omitempty"`   // the files written (with --dry-run: that would be)
	Kept    []string `json:"kept,omitempty"`    // files of the skill that are symlinks there, left as they are
	Removed []string `json:"removed,omitempty"` // files an earlier install wrote that the skill no longer has
	Updated bool     `json:"updated,omitempty"` // the dir held a skill already, whose files were overwritten
	DryRun  bool     `json:"dry_run,omitempty"`
}

func (r SkillInstalled) Text() string {
	dir := core.ShortPath(r.Dir)
	if r.Linked != "" {
		return fmt.Sprintf("%s links to %s: left it as it is", dir, r.Linked)
	}
	verb := "installed"
	if r.Updated {
		verb = "updated"
	}
	if r.DryRun {
		verb = "would write"
	}
	out := fmt.Sprintf("%s %s: %s", verb, dir, strings.Join(r.Wrote, ", "))
	if len(r.Kept) > 0 {
		out += "; left the links " + strings.Join(r.Kept, ", ")
	}
	if len(r.Removed) > 0 {
		if r.DryRun {
			out += "; would remove "
		} else {
			out += "; removed "
		}
		out += strings.Join(r.Removed, ", ")
	}
	return out
}

func skillInstall(c *Ctx, s *Step) (any, error) {
	dir, err := skillDir()
	if err != nil {
		return nil, err
	}
	return installSkill(dir, false)
}

func skillInstallPreview(c *Ctx, s *Step) (any, error) {
	dir, err := skillDir()
	if err != nil {
		return nil, err
	}
	return installSkill(dir, true)
}

// skillManifest is the file, in the skill's folder, listing the files pal installed there: the ones a later
// install may remove when the skill no longer has them. A file the person added is never in it.
const skillManifest = ".pal-installed"

// installSkill writes the embedded skill's files into dir, making it when it is missing; a symlink at dir is left
// as it is (the skill is linked from a checkout), so is a file in it that is a symlink, and dry only reports what
// it would do. Files an earlier install wrote that the skill no longer has are removed.
func installSkill(dir string, dry bool) (SkillInstalled, error) {
	r := SkillInstalled{Dir: dir, DryRun: dry}
	info, err := os.Lstat(dir)
	switch {
	case err == nil && info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(dir)
		if err != nil {
			return r, err
		}
		r.Linked = target
		return r, nil
	case err == nil && !info.IsDir():
		return r, fmt.Errorf("%s is a file, not a folder", core.ShortPath(dir))
	case err == nil:
		r.Updated = true
	case !os.IsNotExist(err):
		return r, err
	}
	names, err := skillFiles()
	if err != nil {
		return r, err
	}
	if !dry {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return r, err
		}
	}
	var mine []string // what this install leaves in dir
	for _, name := range names {
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular()) {
			r.Kept = append(r.Kept, name) // writing would go through the link, or onto something not a file
			continue
		}
		if !dry {
			data, err := skill.Files.ReadFile(name)
			if err != nil {
				return r, err
			}
			if err := core.WriteFile(path, data); err != nil {
				return r, err
			}
		}
		r.Wrote = append(r.Wrote, name)
		mine = append(mine, name)
	}
	old, _ := os.ReadFile(filepath.Join(dir, skillManifest))
	for _, name := range strings.Split(string(old), "\n") {
		if name == "" || name != filepath.Base(name) || slices.Contains(names, name) {
			continue
		}
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !dry {
			if err := os.Remove(path); err != nil {
				return r, err
			}
		}
		r.Removed = append(r.Removed, name)
	}
	if !dry {
		if err := core.WriteFile(filepath.Join(dir, skillManifest), []byte(strings.Join(mine, "\n")+"\n")); err != nil {
			return r, err
		}
	}
	return r, nil
}

// SkillFile is one file of the skill: its name and text.
type SkillFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// SkillText is what skill.show reports: the skill's files, SKILL.md first.
type SkillText struct {
	Files []SkillFile `json:"files"`
}

func (r SkillText) Text() string {
	var b strings.Builder
	for i, f := range r.Files {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "==> %s <==\n%s", f.Name, f.Text)
		if !strings.HasSuffix(f.Text, "\n") {
			b.WriteString("\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func skillShow(c *Ctx, s *Step) (any, error) {
	names, err := skillFiles()
	if err != nil {
		return nil, err
	}
	var r SkillText
	for _, name := range names {
		data, err := skill.Files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		r.Files = append(r.Files, SkillFile{Name: name, Text: string(data)})
	}
	return r, nil
}
