<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mascot-dark.svg">
    <img src="docs/mascot-light.svg" alt="pal's mascot, a small box bot" height="48" align="absmiddle">
  </picture>
  pal
</h1>

pal is a CLI and prompt for [Rex](https://www.superlogical.com). It gives each coding agent its own branch, worktree and terminal, shows me the agent's plans and diffs to review, and cleans up once the branch is merged.

[![CI](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml/badge.svg)](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ChrisMakrutzki/pal)](https://github.com/ChrisMakrutzki/pal/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/ChrisMakrutzki/pal.svg)](https://pkg.go.dev/github.com/ChrisMakrutzki/pal)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

![pal in Rex: Hyper+A opens the prompt over Claude Code, space new makes a worktree for a branch, and a new space opens with Claude starting on the task](docs/pal-demo.gif)

pal is a personal tool that I build for my own daily work. It isn't a product, and I don't promise it fits a production setup.

## Why

I run several coding agents at a time. One fixes an issue while another reviews a PR and a third writes a plan. Each of them needs a branch and a worktree, a terminal to run in and often a dev server, and afterwards I need a way to review what it did. By hand that's a lot of small steps for every task, and cleaning up is more of them.

| Task | With pal | By hand |
|---|---|---|
| Put an agent on issue 42 | `pal space new issue:42 --task "Fix the login timeout"` | name a branch, create the worktree, open a tab, `cd` into it, start the agent, type the task |
| Start the dev server | `pal run start Staging` | find and stop the server another worktree runs on port 4200, open a tab, `cd`, `npm start` |
| Review the agent's change | `pal diff show --wait`, run by the agent | read `git diff` somewhere, then type your remarks into the chat with file and line |
| Clean up | `pal space cleanup` | check each worktree for unmerged work, remove it, close its tab, delete its branch |

pal is opinionated about the tools around it. Worktrees come from [worktrunk](https://github.com/max-sixty/worktrunk), PRs and issues come from GitHub, and the agent is [Claude Code](https://claude.com/claude-code), [Codex](https://github.com/openai/codex) or [pi](https://github.com/badlogic/pi-mono). It runs in Rex and leaves to the `rex` CLI what Rex already does, such as reading a terminal's output, typing into it and reaching other machines.

## Install

You need:

- macOS or Linux, with git.
- [Rex](https://www.superlogical.com). Spaces, run tabs, `pal go` and the review panes live in it.
- [worktrunk](https://github.com/max-sixty/worktrunk) (`wt`). pal makes and removes worktrees through it.
- Your repositories' main checkouts in one folder, `~/projects` unless you set `PAL_PROJECTS`. pal looks there for projects to pick and for the checkout a PR or issue URL belongs to.
- Optionally the [GitHub CLI](https://cli.github.com) (`gh`), for PRs and issues.
- Optionally `claude`, `codex` or `pi`. pal offers the ones it finds on PATH.

Install pal with Go 1.27.3 or later, or download a binary from the [releases](https://github.com/ChrisMakrutzki/pal/releases):

```sh
go install github.com/ChrisMakrutzki/pal/cmd/pal@latest
```

Then install the [agent skill](#the-agent-skill), so your agents know how to use pal:

```sh
pal skill install
```

### The prompt on a key

I open pal with Hyper+A over whatever pane I'm in. [`examples/rex/pal.lua`](examples/rex/pal.lua) sets that up. Add it to `~/.config/rex/init.lua` and the prompt opens in a floating layer over the focused pane, in that pane's directory. The file expects pal at `~/.local/bin/pal`, so change the path if yours is somewhere else (`go install` puts it in `~/go/bin`).

![The pal prompt in a Rex popup over Claude Code and a diff, suggesting branches for space new](docs/pal-rex.png)

### Tab completion

In zsh, source `pal.zsh` from your `~/.zshrc`. The release archives include the file. If you installed with `go install`, download it from the repo:

```sh
mkdir -p ~/.config/pal
curl -fsSL -o ~/.config/pal/pal.zsh https://raw.githubusercontent.com/ChrisMakrutzki/pal/main/pal.zsh
echo 'source ~/.config/pal/pal.zsh' >> ~/.zshrc
```

## Quick start

In a Rex terminal, go to a repository's main checkout and give an agent something to do:

```sh
cd ~/projects/myapp
pal space new issue:42 --task "Fix the login timeout"
```

pal names a branch after the issue (`fix/login-timeout-#42`), makes the worktree, opens a space for it and starts the agent there with your task. A space is a Rex session. The agent is the first of `claude`, `codex` and `pi` that you have installed, unless you pick one with `--agent`. Without `--task` or `--agent` you get the space with a shell in it.

Other targets work the same way. `pr:123` makes the worktree for a PR's branch, a branch name does it for that branch, and `new:fix/login-timeout` starts a new branch. You can also paste a PR or issue URL.

Everything is also in the prompt, which you get by running `pal` with no arguments. It completes commands, PRs, issues, branches and worktrees as you type.

Once a few agents are running, these keep track of them:

```sh
pal go               # jump to a terminal, agents that need you listed first
pal status           # this worktree's changes, commits, PR checks and review
pal branch update    # fetch, then rebase the branch onto the default branch
pal space cleanup    # remove the worktrees that are merged and clean
```

`space cleanup` removes those worktrees with their spaces and their branches, and says why it kept the others. Add `--dry-run` to any command to see its steps without running them.

To let pal run your dev server, tell it how in the project's `.pal/config.toml`:

```toml
[[run]]
name = "Staging"
command = "npm start"
port = 4200
```

`pal run start Staging` then starts it in a `run: Staging` tab of the current space. If another worktree's server holds port 4200, pal stops that one first.

## Reviewing an agent's work

An agent can show me its work twice, first the plan before it builds and then the change once it's done. `pal doc show plan.md` renders a Markdown file in a pane beside the agent's terminal, and `pal diff show` does the same for the worktree's uncommitted changes, a commit or the whole branch.

With `--wait`, the agent waits while I read. I press `c` to comment on a line, and when I'm done I approve with `a` or send the comments back with `s` to ask for changes. The agent gets the verdict and each comment with its file and line.

![Claude Code waiting while its plan is open in pal doc show, with a comment on one line](docs/pal-doc.png)

![Claude Code waiting while its change is open in pal diff show, with a comment for it on one line](docs/pal-diff.png)

The agent runs these commands. The [agent skill](#the-agent-skill) tells the agent when to show a plan or a diff and what to do with the verdict.

## Commands

`pal list` prints every command the current directory can run, and `pal help <command>` explains one. These are built in:

| Commands | What they do |
|---|---|
| `space new`, `space open`, `space close`, `space remove`, `space cleanup`, `space list` | worktrees and their spaces. `space new` takes `pr:<n>`, `issue:<n>`, a branch, `new:<branch>`, or a PR or issue URL. `space open` takes a worktree, a checkout or any folder |
| `run start`, `run stop`, `run logs`, `run wait`, `run list` | the project's run configurations (dev servers) |
| `port list`, `port stop` | the dev servers running in any of the project's worktrees |
| `status`, `branch update` | where a worktree stands, and a rebase onto the default branch |
| `go` | jump to a terminal, with agents that need you listed first |
| `diff show`, `doc show` | a diff or a Markdown file beside the terminal, to comment on and approve |
| `claude update`, `claude restart` | upgrade Claude Code and restart the idle agents that run an older version; `claude restart --force` restarts every idle one, e.g. after a skill, plugin, settings or CLAUDE.md change (busy ones are still skipped) |
| `role list` | the [roles](#roles) that `space new --role` and `space open --role` start an agent with |
| `skill install`, `skill show` | install the agent skill, or print it |

Every command takes `--json` for scripts and agents, `--dry-run` to print its steps without running them, and `-C <dir>` to work in another directory. The exit status is 0 when it worked, 1 when a step failed and 2 for a usage error.

Outside a Rex terminal, the commands that act in Rex say they need it. `status`, `branch update`, `space list`, `port list` and the skill commands still work, and the viewers open in the terminal you're in.

## Configuration

A project's config is an untracked `.pal/config.toml` in its main checkout. Worktrees that pal makes link to it, so every worktree shares one config. A `.pal/config.toml` that a branch commits is ignored.

```toml
[[run]]
name = "Staging"
command = "npm start"
port = 4200

[[tabs]]                 # extra tabs for every new space
name = "build"
command = "npm run watch"

[[commands]]
name = "deploy preview"
description = "deploy this branch to a preview environment"
steps = ['sh ./scripts/deploy-preview.sh "$WORKTREE"']
```

### Your own commands

A command is a name, arguments and a list of steps. The built-in commands are made of the same steps, and `pal list --steps` shows them all. Of those, `sh` runs a shell command and `open.app` opens a worktree in a macOS app, such as your IDE.

Commands for one project go in its `.pal/config.toml`. Commands for every project go in `~/.config/pal/commands/*.toml`, in the same `[[commands]]` format. A project command replaces a user command of the same name, which replaces a built-in.

[`examples/commands/review.toml`](examples/commands/review.toml) is one I use. It adds `pal pr review <pr>`, which opens a PR in its own space with Claude reviewing it:

```toml
[[commands]]
name = "pr review"
description = "open a PR in its own space with claude reviewing it"
requires = ["github"]
steps = [
  'space.open pr:$pr --agent claude --task "Review PR #$pr: diff the branch against main and report findings by file and line. Do not change code."',
]
[[commands.args]]
name = "pr"
complete = "pr"
description = "the PR to review"
```

[`skill/COMMANDS.md`](skill/COMMANDS.md) is the full reference for arguments, completions, step variables, `port_file` and the prompt's `[[keys]]`.

### Roles

A role is a Markdown file whose text pal appends to an agent's system prompt. `pal space new --role <name>` and `pal space open --role <name>` start the role's agent with it. pal ships no roles, and without role files nothing changes.

Roles for every project go in `~/.config/pal/roles/<name>.md` (or `$XDG_CONFIG_HOME/pal/roles`), roles for one project in `.pal/roles/<name>.md` of its main checkout. The file name without `.md` is the role's name, and a project role replaces a user role of the same name.

```markdown
---
description: one line, shown in lists and completions
agent: claude        # optional default agent; --agent overrides it
model: opus          # optional default model; --model overrides it
where: ~/Projects    # optional: a directory, worktree or here
---
Text appended to the agent's system prompt.
```

The frontmatter is optional, and every key in it too. An unknown key, an agent pal doesn't know or a relative `where` is an error naming the file. A `#` after whitespace starts a comment; quote a value (`"…"` or `'…'`) to keep a `#` in it, and an unquoted value that starts with `#` is an error unless it is only a comment. Everything after the closing `---` is the text.

- A role alone starts its agent: `--agent`, else the role's `agent`, else the first installed of claude, codex and pi. `--model` beats the role's `model`.
- A target on the command line beats `where`. Without one, `where: <directory>` opens (or focuses) that folder's space as `space open <directory>` does, `where: here` opens a new tab in the current space in this worktree, and `where: worktree` or no `where` needs a target, as without a role.
- `--agent <agent>@<role>` is `--agent <agent> --role <role>`: `pal space open --agent claude@reviewer`. The `--agent` completion offers `claude@<role>` for every role.
- In the prompt each role is a row of its own (`foreman  steers all spaces (claude, opus)`). A role with a directory or `here` as `where` runs `space open --role <name>` at once; one that needs a target fills in `space new --role <name>` and asks for the target.
- The agent's tab is labelled with the role's name, and its terminal has `PAL_ROLE=<name>` in its environment.
- Only claude takes a role for now (`--append-system-prompt-file`); pal refuses one for codex or pi.
- `pal claude restart` resumes a role's claude with its role file read again as it is now; when that role file is gone, it resumes it without its role and the report says so.

`pal role list` lists the roles with their agent, model, where and description, and `--json` adds each one's file. [`examples/roles/reviewer.md`](examples/roles/reviewer.md) is an example.

## The agent skill

Most calls to pal come from agents, so pal ships a [Claude Code skill](skill/SKILL.md) that teaches an agent to use it. The skill covers handing another agent a task in a new space, closing spaces, running dev servers, and showing you a plan or a diff to review.

`pal skill install` writes it to `~/.claude/skills/pal` (or `$CLAUDE_CONFIG_DIR/skills/pal`), and running it again after an upgrade updates it. The skill is embedded in the binary, so it matches the commands of the version you run.

The CLI is built for the same caller. Every command has `--json` output and `--dry-run`, and the exit codes tell a usage error from a failed step. When an argument is missing, pal answers with the values it can take, and the agent picks one.

## How it works

Built-in commands, your own and a project's all have the same shape, which is a name, arguments and a list of steps such as `space.open` or `sh`. The built-ins are defined in Go (`internal/pal/builtin.go`), the others in TOML.

`host/` holds what pal needs from Rex (spaces, tabs, terminals, a pane beside this one), and `host/rex` talks to Rex through the `rex` CLI. A step that acts in Rex says so, and fails outside it.

The prompt and the review viewers are [Bubble Tea](https://github.com/charmbracelet/bubbletea) programs. They take their colours from the terminal's own palette, so they match your theme.

## Status

I use pal every day on macOS, in Rex. CI runs the tests on macOS and Linux. It's a 0.x release, so commands may still change before 1.0.

## Development

```sh
go vet ./... && go test ./...
go build -o ~/.local/bin/pal ./cmd/pal
```

Issues and pull requests are welcome.

## License

[MIT](LICENSE)
