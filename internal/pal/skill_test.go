package pal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ChrisMakrutzki/pal/skill"
)

func TestInstallSkillFresh(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".claude", "skills", "pal")
	r, err := installSkill(dir, true)
	if err != nil || r.Updated || r.Linked != "" || len(r.Wrote) == 0 || r.Wrote[0] != "SKILL.md" {
		t.Fatalf("dry run: %+v, %v", r, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dry run made %s", dir)
	}
	r, err = installSkill(dir, false)
	if err != nil || r.Updated || !slices.Contains(r.Wrote, "SHOW.md") {
		t.Fatalf("install: %+v, %v", r, err)
	}
	want, _ := skill.Files.ReadFile("SKILL.md")
	if got, err := os.ReadFile(filepath.Join(dir, "SKILL.md")); err != nil || string(got) != string(want) {
		t.Fatalf("SKILL.md not written: %v", err)
	}
	if !strings.HasPrefix(r.Text(), "installed ") {
		t.Fatalf("text: %q", r.Text())
	}
}

func TestInstallSkillUpdates(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(dir, "NOTES.md"), []byte("mine"), 0o644)
	r, err := installSkill(dir, false)
	if err != nil || !r.Updated {
		t.Fatalf("update: %+v, %v", r, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "SKILL.md")); string(got) == "old" {
		t.Fatal("SKILL.md not overwritten")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "NOTES.md")); string(got) != "mine" {
		t.Fatal("a file not of the skill was touched")
	}
}

func TestInstallSkillLeavesLink(t *testing.T) {
	tmp := t.TempDir()
	target, dir := filepath.Join(tmp, "checkout"), filepath.Join(tmp, "pal")
	os.Mkdir(target, 0o755)
	os.Symlink(target, dir)
	for _, dry := range []bool{true, false} {
		r, err := installSkill(dir, dry)
		if err != nil || r.Linked != target || len(r.Wrote) != 0 {
			t.Fatalf("dry %v: %+v, %v", dry, r, err)
		}
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Fatalf("wrote through the link: %v", entries)
	}
	if !strings.Contains((SkillInstalled{Dir: dir, Linked: target}).Text(), "links to "+target) {
		t.Fatal("text does not name the link")
	}
}

func TestSkillShow(t *testing.T) {
	res, err := skillShow(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	text := res.(SkillText).Text()
	if !strings.HasPrefix(text, "==> SKILL.md <==\n---\nname: pal") || !strings.Contains(text, "==> SHOW.md <==") {
		t.Fatalf("text: %.200q", text)
	}
}

// A file of the skill that is a symlink is left alone, not written through.
func TestInstallSkillLeavesLinkedFile(t *testing.T) {
	tmp := t.TempDir()
	dir, outside := filepath.Join(tmp, "pal"), filepath.Join(tmp, "mine.md")
	os.Mkdir(dir, 0o755)
	os.WriteFile(outside, []byte("mine"), 0o644)
	os.Symlink(outside, filepath.Join(dir, "SHOW.md"))
	r, err := installSkill(dir, false)
	if err != nil || !slices.Contains(r.Kept, "SHOW.md") || slices.Contains(r.Wrote, "SHOW.md") {
		t.Fatalf("install: %+v, %v", r, err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "mine" {
		t.Fatal("wrote through the link")
	}
}

// Files an earlier install wrote and the skill no longer has go; the person's own files stay.
func TestInstallSkillRemovesWhatItNoLongerHas(t *testing.T) {
	dir := t.TempDir()
	if _, err := installSkill(dir, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "OLD.md"), []byte("from an older pal"), 0o644)
	os.WriteFile(filepath.Join(dir, "NOTES.md"), []byte("mine"), 0o644)
	manifest, _ := os.ReadFile(filepath.Join(dir, skillManifest))
	os.WriteFile(filepath.Join(dir, skillManifest), append(manifest, "OLD.md\n../escape.md\n"...), 0o644)
	os.WriteFile(filepath.Join(filepath.Dir(dir), "escape.md"), []byte("x"), 0o644)
	r, err := installSkill(dir, true)
	if err != nil || !slices.Equal(r.Removed, []string{"OLD.md"}) {
		t.Fatalf("dry run: %+v, %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "OLD.md")); err != nil {
		t.Fatal("the dry run removed a file")
	}
	if r, err = installSkill(dir, false); err != nil || !slices.Equal(r.Removed, []string{"OLD.md"}) {
		t.Fatalf("install: %+v, %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "OLD.md")); !os.IsNotExist(err) {
		t.Error("OLD.md is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, "NOTES.md")); err != nil {
		t.Error("the person's file went")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape.md")); err != nil {
		t.Error("a file outside the folder went")
	}
}

// The skill goes where Claude Code reads skills: ~/.claude, or $CLAUDE_CONFIG_DIR when set.
func TestSkillDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got, err := skillDir(); err != nil || got != filepath.Join(home, ".claude", "skills", "pal") {
		t.Errorf("default: %s %v", got, err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "/cfg")
	if got, err := skillDir(); err != nil || got != "/cfg/skills/pal" {
		t.Errorf("$CLAUDE_CONFIG_DIR: %s %v", got, err)
	}
}
