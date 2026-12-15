<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/mascot-dark.svg">
    <img src="docs/mascot-light.svg" alt="pal's mascot, a small box bot" height="48" align="absmiddle">
  </picture>
  pal
</h1>

A CLI and prompt for running coding agents in parallel, each on its own branch.

[![CI](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml/badge.svg)](https://github.com/ChrisMakrutzki/pal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ChrisMakrutzki/pal)](https://github.com/ChrisMakrutzki/pal/releases)
[![Go Reference](https://pkg.go.dev/badge/github.com/ChrisMakrutzki/pal.svg)](https://pkg.go.dev/github.com/ChrisMakrutzki/pal)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

![pal in Rex: Hyper+A opens the prompt over Claude Code, space new makes a worktree for a branch, and a new space opens with Claude starting on the task](docs/pal-demo.gif)

## Why

Coding agents are good enough now that I run several at a time: one fixes an issue, another reviews a PR, a third writes a plan. Each one needs its own branch and worktree, a terminal to run in, often a dev server, and a way for me to review what it did. Setting that up by hand every time is a lot of small steps, and cleaning up afterwards is more of them.

pal does those steps for me. It's opinionated: worktrees come from [worktrunk](https://github.com/max-sixty/worktrunk), PRs and issues from GitHub, and the agents are [Claude Code](https://claude.com/claude-code), [Codex](https://github.com/openai/codex) or [pi](https://github.com/badlogic/pi-mono), whichever you have installed. It runs in [Rex](https://www.superlogical.com) and the [herdr app](https://herdr.dev/), and in a plain terminal with fewer features.

| Task | With pal | By hand |
|---|---|---|
| Put an agent on issue 42 | `pal space new issue:42 --task "Fix the login timeout"` | read the issue, name a branch, create the worktree, open a tab, `cd` into it, start the agent, paste the issue |
| Start the dev server | `pal run start Staging` | find and stop the server another worktree runs on port 4200, open a tab, `cd`, `npm start` |
| Review the agent's change | `pal diff show --wait`, run by the agent | read `git diff` somewhere, then type your remarks into the chat with file and line |
| Clean up | `pal space cleanup` | check each worktree for unmerged work, remove it, close its tab, delete its branch |

## How I use it

1. I press Hyper+A, my shortcut for the pal prompt, over any terminal and type `space new issue:42 --task "Fix the login timeout"`. pal names a branch after the issue (`fix/login-timeout-#42`), makes the worktree, opens a space for it (a session in Rex, a space in the herdr app) and starts the agent there with my task.
2. The agent writes a plan and shows it to me with `pal doc show`, and I [review it](#reviewing-an-agents-work) in a pane beside the terminal.
3. It builds, starts the dev server with `pal run start`, and shows me its change with `pal diff show` for the same review.
4. Meanwhile `pal go` jumps to whichever agent needs me, and `pal status` shows where a branch stands: changes, commits, the PR's checks and review.
5. Once the PRs are merged, `pal space cleanup` removes the worktrees, their spaces and their branches, and says why it kept the rest.

Run `pal` with no arguments for the prompt. It completes commands, PRs, issues, branches and worktrees as you type.

## Reviewing an agent's work

An agent can show you its work at two points: the plan before it builds, and the change once it's done. `pal doc show plan.md` renders a Markdown file in a pane beside the terminal, and `pal diff show` does the same for the worktree's changes, a commit or the whole branch. With `--wait`, the agent waits while you comment on lines. Then you approve with `a`, or send the comments back with `s` to ask for changes. The agent gets your verdict and each comment with its file and line.

![Claude Code waiting while its plan is open in pal doc show, with a comment on one line](docs/pal-doc.png)

![Claude Code waiting while its change is open in pal diff show, with a comment for it on one line](docs/pal-diff.png)

## Install

With Go 1.27.3 or later:

```sh
go install github.com/ChrisMakrutzki/pal/cmd/pal@latest
```

or download a binary from the [releases](https://github.com/ChrisMakrutzki/pal/releases).

In zsh, source `pal.zsh` from your `~/.zshrc`. It adds tab completion and a `pal` function that changes the shell's directory when a command opens or removes a worktree, which a program can't do for its parent shell. The release archives include `pal.zsh`; with `go install`, download it from the repo:

```sh
mkdir -p ~/.config/pal
curl -fsSL -o ~/.config/pal/pal.zsh https://raw.githubusercontent.com/ChrisMakrutzki/pal/main/pal.zsh
echo 'source ~/.config/pal/pal.zsh' >> ~/.zshrc
```

Then install the [agent skill](#the-agent-skill) with `pal skill install`.

### Requirements

- macOS or Linux, with git.
- [worktrunk](https://github.com/max-sixty/worktrunk) (`wt`): pal makes and removes worktrees through it.
- Your repositories' main checkouts in one folder, `~/projects` unless you set `PAL_PROJECTS`. pal looks there for projects to pick and for the checkout a PR or issue URL belongs to.
- Optional: the [GitHub CLI](https://cli.github.com) (`gh`) for PRs and issues.
- Optional: `claude`, `codex` or `pi` for agents. pal offers only the ones it finds on PATH, and a `--task` without `--agent` goes to the first of them in that order. `--model` and `--allow-dir` are passed in each agent's own spelling.
- Optional: [Rex](https://www.superlogical.com) or the [herdr app](https://herdr.dev/), for spaces, tabs and the floating prompt.

## Terminal apps

pal detects the app it runs in and acts there. `--host rex`, `--host herdr-app` or `--host none` overrides the detection.

| | A space is | Run configurations run in | Agents |
|---|---|---|---|
| Rex | a session | a `run: <name>` tab of the space | started in a tab |
| herdr app | a space | a `run: <name>` tab of the space | started in a tab |
| plain terminal | the worktree's directory (`cd` into it) | the background, with a log under `~/.local/state/pal/logs/` | not started |

In both apps, `pal agent` lists, reads and messages the agents. In Rex, `pal agent wait` only works for Claude Code; Rex can't tell when Codex or pi is working.

![The pal prompt in a Rex popup over Claude Code and a diff, suggesting branches for space new](docs/pal-rex.png)

To open the prompt with a key, see [`examples/rex/pal.lua`](examples/rex/pal.lua) for Rex and the mod in [`examples/herdr-app/mods/pal`](examples/herdr-app/mods/pal) for the herdr app. Both bind Hyper+A and show pal over the focused pane, in that pane's directory.

## Commands

`pal list` prints every command the current directory can run, and `pal help <command>` explains one. The built-in ones:

| Commands | What they do |
|---|---|
| `space new`, `space open`, `space close`, `space remove`, `space cleanup`, `space list` | worktrees and their spaces. A target is `pr:<n>`, `issue:<n>`, a branch, `new:<branch>`, or a PR or issue URL |
| `run start`, `run stop`, `run logs`, `run wait`, `run list` | the project's run configurations (dev servers) |
| `port list`, `port stop` | the dev servers running in any of the project's worktrees |
| `status`, `branch update` | where a worktree stands; fetch and rebase it onto the default branch |
| `agent start`, `agent list`, `agent send`, `agent read`, `agent wait`, `go` | start, list (filtered by `--dir`, `--label`), message and wait on agents (the first of several); `go` jumps to the one that needs you |
| `diff show`, `doc show` | a diff or a Markdown file beside the terminal, where you can comment on lines and approve |
| `claude update`, `claude restart` | upgrade Claude Code and restart the idle agents that run an older version |
| `open github`, `open pr`, `open issue`, `open finder` | open a worktree or its PR in GitHub or Finder (Finder: macOS only) |
| `host` | the terminal app pal runs in (`rex`, `herdr-app` or `none`) and its session |
| `skill install`, `skill show` | install the [agent skill](#the-agent-skill), or print it |

Every command takes `--json` for scripts and agents and `--dry-run` to print its steps without running them. `--on <machine>` runs it on another of your machines, through the terminal app (Rex: a `rex hosts` label, the herdr app: an `hc` machine), with the pal installed there. Exit status is 0 when it worked, 1 when a step failed and 2 for a usage error.

## Configuration

A project's config is an untracked `.pal/config.toml` in its main checkout. Worktrees that pal makes link to it; a worktree with a `.pal` of its own uses that one instead, unless the project is sandboxed.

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

[sandbox]                # one container per space
runtime = "apple"
image = "ubuntu:24.04"
cpus = 4                 # optional, like memory, env and mounts
memory = "8G"
env = ["GH_TOKEN"]       # passed with their values when set, read again at each exec
mounts = ["~/notes"]     # extra folders, at the same path
```

With `[sandbox]`, each new space gets its own container from Apple's `container` CLI (macOS 26, Apple silicon), named `pal-<repo>-<space>` and mounting the worktree, its git data and the agent's `--allow-dir` folders: pal starts it when the space opens, stops it when the space closes and deletes it with the worktree. The space shows a 🔒 in front of its name. Agents, run configurations and tab commands run inside it through `container exec` (with `TERM` passed, and the default agent looked up in the image); shells stay on the host. A `.pal/config.toml` pal can't read stops agents, run configurations and tab commands rather than running them on the host. The main checkout's `.git` and `.pal` are read-only in the container, so code there can't change the git config, hooks or pal config the host later runs; in a linked worktree, `.git`'s objects, refs and logs and the worktree's own git dir stay writable, so commits, branches and stashes work. In a space on the main checkout all of `.git` is read-only, so `git add`, `commit` and `checkout` fail in its container. In a sandboxed project pal reads its config only from the main checkout's `.pal`, which it makes as an empty folder when there is none and mounts read-only, and `[sandbox]` is read only from there in any project. A worktree `.pal` that isn't pal's link to the main checkout's, one a container could have put there, stops pal's commands in that worktree until you remove it. An `--allow-dir` folder or `mounts` entry inside `.git` or `.pal`, or one that shows them through a symlink, is an error. A container made before this version still has them read-write; remove it and reopen the space to recreate it.

Since the container can write a linked worktree's `.git` file and its git dir, pal keeps its own record of both when the space opens, in `~/.local/state/pal/sandboxes/<container>/git.json`, which the container can't see. The git and gh commands pal runs in that worktree (status, cleanup, review, listing) use the main checkout's `.git` and the recorded git dir, whatever the container wrote to those files, and pal refuses to run wt there. pal lists worktrees with `git worktree list` in the main checkout, which runs nothing inside them. Before removing a sandboxed worktree, pal stops its container and checks its git files against the record, and refuses the removal when they were changed. pal also records the worktree's branch when the space is first opened, before its container exists (none when a container was already there), and deletes only that branch, and only while the worktree's HEAD still points at it: otherwise cleanup keeps the branch and `--delete-branch` refuses the removal. A space opened before this version has no recorded branch, so `--delete-branch` is refused there. `extensions.worktreeConfig` can't be used with `[sandbox]`: git would then read a per-worktree config the container controls, so pal refuses to open or run git in such a space. Git can run git inside a submodule, under the submodule's own config, which the container can write, so pal's git in a sandboxed worktree runs status and diff with `--ignore-submodules=dirty`, fetches without recursing, and refuses the git commands that could run git inside a submodule (among them `git stash push`, so `pal branch update` there won't rebase over uncommitted changes: commit them first). Changes inside a submodule, as opposed to its recorded commit, don't show in pal's status or diffs of a sandboxed worktree. Removing a sandboxed worktree that holds a submodule needs `--force`, since pal can't check the submodule's changes, and goes without wt, with `git worktree remove`. A space opened before this version has no record until it is reopened, and is protected from then on. `claude restart` takes a sandboxed claude's worktree from that record too, so it can't restart one in a space opened before this version (reopen it). A space on a main checkout gets a record of its checkout instead (`checkout.json` next to `git.json`), which pins no git and serves only `claude restart`, so restart works there once the space is reopened after this version. Your own shells, `[[commands]]` and tab commands in the worktree run plain git and are not covered.

Each sandbox has its own Claude config dir at `~/.local/state/pal/sandboxes/<container>/claude`, where its agents keep their session records, so `pal agent list`, `agent wait`, `claude restart` and `space cleanup` see them. The host's `~/.claude` is not shared with the container: log in once per sandbox, or pass `ANTHROPIC_API_KEY` through `env`. A container made before this version has no such dir; remove and reopen the space to recreate it. pal seeds a new sandbox's config dir with a `.claude.json` that marks Claude's first-run screens done and trusts the worktree, so Claude opens straight at its prompt; a sandbox made before this version shows those screens until its space is removed and reopened.

The `env` names are passed with the values they have in pal's environment when the container is made, and again at each `container exec` (agents, run configurations, tab commands, `claude restart`), so a container that already runs gets the values pal has now. Values never go on a command line: each exec gets its own 0600 file in `~/.local/state/pal/sandboxes/<container>/env`, which the container can't see, and pal removes those older than a day. A variable unset now keeps the value the container was made with. When `env` lists any of `GIT_AUTHOR_NAME`, `GIT_AUTHOR_EMAIL`, `GIT_COMMITTER_NAME` and `GIT_COMMITTER_EMAIL`, each listed one must be set and non-empty for `pal agent start`, or a new space with an agent, to start an agent in the sandbox; otherwise the agent would commit under another identity.

Your own commands go in `~/.config/pal/commands/*.toml`, in the same `[[commands]]` format. A command is a list of steps: `pal list --steps` shows the built-in ones, `sh` runs a shell command and `open.app` opens a worktree in a macOS app, such as your IDE. [`examples/commands/review.toml`](examples/commands/review.toml) opens a PR in its own space with an agent reviewing it.

## The agent skill

pal carries a [Claude Code skill](skill/SKILL.md) that teaches an agent to use it: how to hand another agent a task in a new space, close spaces, run dev servers, and show you a plan or a diff to review. `pal skill install` writes it to `~/.claude/skills/pal` (or `$CLAUDE_CONFIG_DIR/skills/pal`), and running it again after an upgrade updates it. The skill is embedded in the binary, so it always matches the commands it describes.

## How it works

Built-in commands, your own and a project's are the same thing: a name, arguments and a list of steps such as `space.open` or `sh`. The built-ins are defined in Go (`internal/pal/builtin.go`), the others in TOML. A project command replaces a user command of the same name, which replaces a built-in.

Each terminal app is a package under `host/` that registers itself and says what it can do: spaces, tabs, agents, panes beside a terminal. Steps ask for a capability rather than an app. In a plain terminal a command just does less: a dev server runs in the background with a log, because there's no tab to put it in.

Most calls to pal come from agents, so every command has `--json` output, `--dry-run`, and exit codes that tell a usage error from a failed step. A missing argument comes back with the values it can take, and the agent picks one.

The prompt and the review viewers are [Bubble Tea](https://github.com/charmbracelet/bubbletea) programs. They take their colours from the terminal's own palette, so they match your theme.

## Status

I use pal every day on macOS, in Rex and the herdr app. CI runs the tests on macOS and Linux. It's a 0.x release, so commands may still change before 1.0.

## Development

```sh
go vet ./... && go test ./...
go build -o ~/.local/bin/pal ./cmd/pal
```

Issues and pull requests are welcome.

## License

[MIT](LICENSE)
