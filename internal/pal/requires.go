package pal

import (
	"strings"

	"github.com/ChrisMakrutzki/pal/core"
	"github.com/ChrisMakrutzki/pal/host"
)

// A command's Requires names what it needs from where it runs; pal hides it elsewhere, and refuses to run it there
// with a usage error naming what is missing.
var requirements = map[string]struct {
	what string // "needs <what>"
	met  func(c *Ctx) bool
}{
	"repo":   {"a git repository", func(c *Ctx) bool { return c.Repo }},
	"github": {"a repository on GitHub", func(c *Ctx) bool { return c.Repo && core.IsGitHub(c.Main) }},
	"run": {"run configurations ([[run]] in .pal/config.toml)", func(c *Ctx) bool {
		cfgs, err := c.runs()
		return err == nil && len(cfgs) > 0
	}},
	"app": {"a terminal app", func(c *Ctx) bool { return host.IsApp(c.Host) }},
}

// unmet is what cmd needs that c lacks, "" when nothing. Each requirement is checked once per context.
func (c *Ctx) unmet(cmd Command) string {
	for _, r := range cmd.Requires {
		met, ok := c.has[r]
		if !ok {
			met = requirements[r].met(c)
			if c.has == nil {
				c.has = map[string]bool{}
			}
			c.has[r] = met
		}
		if !met && r == "app" { // the apps are known once their packages have registered, after this table is made
			return requirements[r].what + " (" + strings.Join(host.Apps(), ", ") + ")"
		}
		if !met {
			return requirements[r].what
		}
	}
	return ""
}
