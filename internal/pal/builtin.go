package pal

import (
	"slices"
	"strings"
)

// Builtins are the global commands: they work in any directory; those that need Rex say so (Requires rex).
//
// Names are a thing, then what to do with it (space new, run stop), so typing the thing lists all it can do; each verb
// means the same everywhere (list, stop, …). go and status are short because they are used the most.
//
// Most are one step under a command's name: of takes the step's arguments and description, so they are written
// once. The others pick their own arguments for a step that does more (space.open).
func Builtins() []Command {
	repo, rex := []string{"repo"}, []string{"rex"}
	spaces, runs := []string{"repo", "rex"}, []string{"run", "rex"}
	cmds := []Command{
		// spaces
		{Name: "space new", Requires: spaces,
			Description: "make a worktree and its space for a PR, an issue or a branch; a name no branch has yet makes a new branch",
			Args: append([]Arg{{Name: "target", Complete: "target", OptionalWith: "role",
				Description: "pr:N, issue:N, a GitHub PR or issue URL, or a branch name (new or existing); with --role left out for the role's where"}}, append(slices.Clone(agentFlags), baseArg)...),
			Steps: []string{"space.open $target --agent=$agent --role=$role --task=$task --model=$model --allow-dir=$allow_dir --no-focus=$no_focus --base=$base"}},
		{Name: "space open", Requires: rex, Description: "show the space of a checkout or any folder, making it if none shows it: pick a worktree or project, or type a path (tab goes into a folder)",
			Args: append([]Arg{{Name: "dir", Complete: "folder", OptionalWith: "role",
				Description: "a worktree or main checkout of any project, or a folder: ~/…, /… or ./…; with --role left out for the role's where"}},
				append(slices.Clone(agentFlags), Arg{Name: "command", Flag: true, Description: "a new space's first tab runs this instead of a shell, e.g. a board"},
					Arg{Name: "replace", Flag: true, Bool: true, Description: "close a space already showing the folder and make it anew"})...),
			Steps: []string{"space.open $dir --dir --agent=$agent --role=$role --task=$task --model=$model --allow-dir=$allow_dir --command=$command --replace=$replace --no-focus=$no_focus"}},
		of("space.list", Command{Requires: repo, Description: "list this project's worktrees: branch, and whether a space shows it"}),
		of("space.close", Command{Requires: spaces, Description: "close a worktree's space, keeping the worktree"}),
		of("space.remove", Command{Requires: spaces, Confirm: true, Description: "remove a worktree (and its merged branch, a squash-merged PR included) and close its space"}),
		of("space.cleanup", Command{Requires: spaces, Confirm: true,
			Description: "remove every worktree that is merged and clean, with its space; list why the others stay (--dry-run: only list)"}),

		// the branch
		of("branch.update", Command{Requires: repo,
			Description: "fetch, then rebase a worktree's branch onto origin's default branch (that one itself: fast-forward); conflicts change nothing"}),
		of("status", Command{Requires: repo,
			Description: "where this worktree stands: changes, commits, its PR's checks and review, and its running dev servers"}),

		// run configurations and ports
		of("run.start", Command{Requires: runs, Description: "start one of the project's run configurations (dev servers and the like)"}),
		of("run.stop", Command{Requires: runs, Description: "stop a running run configuration"}),
		of("run.logs", Command{Requires: runs, Description: "show a run configuration's output (its tab)"}),
		of("run.wait", Command{Requires: runs}),
		of("run.list", Command{Requires: []string{"run"}, Description: "list the project's run configurations and whether they run"}),
		of("port.list", Command{Description: "list the dev servers running in this project's checkouts (worktrees too), by port"}),
		of("port.stop", Command{Requires: rex, Confirm: true, Description: "stop the dev server on a port, in whichever worktree it runs"}),
		of("port.stop.all", Command{Requires: rex, Confirm: true,
			Description: "stop every dev server in this project's checkouts, worktrees too (--everywhere: every checkout under the projects folder; --dry-run: only list)"}),

		// terminals
		of("go", Command{Requires: rex, Description: "jump to a terminal: agents that need you first, then recent ones"}),

		// showing the person something
		of("diff.show", Command{Requires: repo}),
		of("doc.show", Command{}),

		// claude
		of("claude.update", Command{Description: "upgrade claude and restart Rex's idle claudes on an older version"}),
		of("claude.restart", Command{Requires: rex,
			Description: "restart Rex's idle claudes on an older version (--force: every idle one; --dry-run: only list them)"}),

		// roles
		of("role.list", Command{Description: "list the role files that --role starts an agent with: name, agent, model, where, description"}),

		// pal's own agent skill
		of("skill.install", Command{}),
		of("skill.show", Command{}),
	}
	for i := range cmds {
		cmds[i].Source = "builtin"
	}
	return cmds
}

// of is the command that runs one step under the step's name with its dot as a space (run.start: run start),
// taking the step's arguments; c adds what a command has beyond a step, and a description when the step's own
// doesn't speak to a person at the prompt.
func of(step string, c Command) Command {
	p, ok := primitives[step]
	if !ok {
		panic("pal: no step " + step)
	}
	c.Name = strings.ReplaceAll(step, ".", " ")
	c.Args = slices.Clone(p.Args)
	if c.Description == "" {
		c.Description = p.Description
	}
	c.Steps = []string{p.template()}
	return c
}

// template is the step as a command's step that passes every argument on by name: run.logs $config --lines=$lines.
func (p Primitive) template() string {
	parts := []string{p.Name}
	for _, a := range p.Args {
		if a.Flag {
			parts = append(parts, a.FlagName()+"=$"+a.Name)
		} else {
			parts = append(parts, "$"+a.Name)
		}
	}
	return strings.Join(parts, " ")
}
