<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mascot-dark.svg">
    <img src="docs/mascot-light.svg" alt="pal's mascot, a small box bot" height="48" align="absmiddle">
  </picture>
  pal
</h1>

A CLI and prompt for [Rex](https://www.superlogical.com) that runs coding agents in parallel, each on its own branch.

[![CI](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml/badge.svg)](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ChrisMakrutzki/pal)](https://github.com/ChrisMakrutzki/pal/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/ChrisMakrutzki/pal.svg)](https://pkg.go.dev/github.com/ChrisMakrutzki/pal)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

![pal in Rex: Hyper+A opens the prompt over Claude Code, space new makes a worktree for a branch, and a new space opens with Claude starting on the task](docs/pal-demo.gif)

## Why

Coding agents are good enough now that I run several at a time. One fixes an issue while another reviews a PR and a third writes a plan. Each of them needs its own branch and worktree, a terminal to run in and often a dev server, and I need a way to review what it did. Setting that up by hand is a lot of small steps every time, and cleaning up afterwards is more of them.

pal does those steps for me. It's opinionated about the tools. Worktrees come from [worktrunk](https://github.com/max-sixty/worktrunk), PRs and issues come from GitHub, and the agents are [Claude Code](https://claude.com/claude-code), [Codex](https://github.com/openai/codex) or [pi](https://github.com/badlogic/pi-mono), whichever you have installed. pal runs in [Rex](https://www.superlogical.com) and does only what Rex can't do by itself. Reading a terminal, typing into it and messaging agents are the `rex` CLI's job.

| Task | With pal | By hand |
|---|---|---|
| Put an agent on issue 42 | `pal space new issue:42 --task "Fix the login timeout"` | read the issue, name a branch, create the worktree, open a tab, `cd` into it, start the agent, paste the issue |
| Start the dev server | `pal run start Staging` | find and stop the server another worktree runs on port 4200, open a tab, `cd`, `npm start` |
| Review the agent's change | `pal diff show --wait`, run by the agent | read `git diff` somewhere, then type your remarks into the chat with file and line |
| Clean up | `pal space cleanup` | check each worktree for unmerged work, remove it, close its tab, delete its branch |

## How I use it

1. I press Hyper+A, my shortcut for the pal prompt, over any terminal and type `space new issue:42 --task "Fix the login timeout"`. pal names a branch after the issue (`fix/login-timeout-#42`), makes the worktree, opens a space for it (a Rex session) and starts the agent there with my task.
2. The agent writes a plan and shows it to me with `pal doc show`, and I [review it](#reviewing-an-agents-work) in a pane beside the terminal.
3. It builds, starts the dev server with `pal run start`, and shows me its change with `pal diff show`, which I review the same way.
4. Meanwhile `pal go` jumps to whichever agent needs me, and `pal status` shows where a branch stands, with its changes, its commits and the PR's checks and review.
5. Once the PRs are merged, `pal space cleanup` removes the worktrees, their spaces and their branches, and says why it kept the rest.

Run `pal` with no arguments for the prompt. It completes commands, PRs, issues, branches and worktrees as you type.

## Reviewing an agent's work

An agent can show you its work twice, first the plan before it builds and then the change once it's done. `pal doc show plan.md` renders a Markdown file in a pane beside the terminal, and `pal diff show` does the same for the worktree's changes, a commit or the whole branch. With `--wait`, the agent waits while you comment on lines. When you're done, you approve with `a`, or send the comments back with `s` to ask for changes. The agent gets your verdict and each comment with its file and line.

![Claude Code waiting while its plan is open in pal doc show, with a comment on one line](docs/pal-doc.png)

![Claude Code waiting while its change is open in pal diff show, with a comment for it on one line](docs/pal-diff.png)

## Install

With Go 1.27.3 or later:

```sh
go install github.com/ChrisMakrutzki/pal/cmd/pal@latest
```

Or download a binary from the [releases](https://github.com/ChrisMakrutzki/pal/releases).

In zsh, source `pal.zsh` from your `~/.zshrc` for tab completion. The release archives include `pal.zsh`. If you installed with `go install`, download it from the repo:

```sh
mkdir -p ~/.config/pal
curl -fsSL -o ~/.config/pal/pal.zsh https://raw.githubusercontent.com/ChrisMakrutzki/pal/main/pal.zsh
echo 'source ~/.config/pal/pal.zsh' >> ~/.zshrc
```

Then install the [agent skill](#the-agent-skill) with `pal skill install`.

### Requirements

- macOS or Linux, with git.
- [worktrunk](https://github.com/max-sixty/worktrunk) (`wt`). pal makes and removes worktrees through it.
- Your repositories' main checkouts in one folder, `~/projects` unless you set `PAL_PROJECTS`. pal looks there for projects to pick and for the checkout a PR or issue URL belongs to.
- Optionally, the [GitHub CLI](https://cli.github.com) (`gh`) for PRs and issues.
- Optionally, `claude`, `codex` or `pi` for agents. pal offers only the ones it finds on PATH, and a `--task` without `--agent` goes to the first of them in that order. `--model` and `--allow-dir` are passed on in each agent's own spelling.
- [Rex](https://www.superlogical.com), for spaces, tabs and the floating prompt. Outside Rex, commands that act in Rex (spaces, run tabs, `go`, `port stop`, `claude restart`) say they need it. The rest works, and the viewers open in the terminal itself.

## Rex

A space is a Rex session, a run configuration runs in a `run: <name>` tab of the space, and an agent starts in the space's first tab. `pal go` lists Rex's terminals and puts the agents that need you first. An agent's status is what it reports to Rex, and otherwise comes from Claude Code's own session record.

Reading and typing into terminals, including ones on other machines (`rex -S HOST`), is something Rex does by itself, so agents use the `rex` CLI for it.

![The pal prompt in a Rex popup over Claude Code and a diff, suggesting branches for space new](docs/pal-rex.png)

To open the prompt with a key, see [`examples/rex/pal.lua`](examples/rex/pal.lua). It binds Hyper+A and shows pal over the focused pane, in that pane's directory.

## Commands

`pal list` prints every command the current directory can run, and `pal help <command>` explains one. The built-in ones:

| Commands | What they do |
|---|---|
| `space new`, `space open`, `space close`, `space remove`, `space cleanup`, `space list` | worktrees and their spaces. A target is `pr:<n>`, `issue:<n>`, a branch, `new:<branch>`, or a PR or issue URL |
| `run start`, `run stop`, `run logs`, `run wait`, `run list` | the project's run configurations (dev servers) |
| `port list`, `port stop` | the dev servers running in any of the project's worktrees |
| `status`, `branch update` | where a worktree stands; fetch and rebase it onto the default branch |
| `go` | jump to a terminal, with agents that need you listed first |
| `diff show`, `doc show` | a diff or a Markdown file beside the terminal, where you can comment on lines and approve |
| `claude update`, `claude restart` | upgrade Claude Code and restart the idle agents that run an older version |
| `skill install`, `skill show` | install the [agent skill](#the-agent-skill), or print it |

Every command takes `--json` for scripts and agents and `--dry-run` to print its steps without running them. Exit status is 0 when it worked, 1 when a step failed and 2 for a usage error.

## Configuration

A project's config is an untracked `.pal/config.toml` in its main checkout. Worktrees that pal makes link to it. A worktree with an untracked `.pal` of its own uses that one instead, and a `.pal/config.toml` that the branch commits is ignored.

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

pal no longer reads a `[sandbox]` table and warns when a config still has one. Spaces, agents, run configurations and tab commands all run on the host. Any containers it left behind are the `pal-*` ones in `container ls -a`. Remove each with `container rm <name>`, and their state with `rm -rf ~/.local/state/pal/sandboxes`.

Your own commands go in `~/.config/pal/commands/*.toml`, in the same `[[commands]]` format. A command is a list of steps, and `pal list --steps` shows the built-in ones. Of those, `sh` runs a shell command and `open.app` opens a worktree in a macOS app, such as your IDE. [`examples/commands/review.toml`](examples/commands/review.toml) opens a PR in its own space with an agent reviewing it.

## The agent skill

pal comes with a [Claude Code skill](skill/SKILL.md) that teaches an agent to use it. The skill covers handing another agent a task in a new space, closing spaces, running dev servers, and showing you a plan or a diff to review. `pal skill install` writes it to `~/.claude/skills/pal` (or `$CLAUDE_CONFIG_DIR/skills/pal`), and running it again after an upgrade updates it. The skill is embedded in the binary, so it always matches the commands it describes.

## How it works

Built-in commands, your own commands and a project's all have the same shape, which is a name, arguments and a list of steps such as `space.open` or `sh`. The built-ins are defined in Go (`internal/pal/builtin.go`), the others in TOML. A project command replaces a user command of the same name, which replaces a built-in.

`host/` holds what pal needs from Rex (spaces, tabs, terminals, a pane beside this one), and `host/rex` talks to Rex through the `rex` CLI. A step that acts in Rex says so, and fails outside it.

Most calls to pal come from agents. That's why every command has `--json` output, `--dry-run`, and exit codes that tell a usage error from a failed step. When an argument is missing, pal answers with the values it can take, and the agent picks one.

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
