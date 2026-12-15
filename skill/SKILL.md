---
name: pal
model: sonnet
description: "Use `pal` for worktree spaces and project commands in whatever terminal app this runs in (Rex, herdr app, plain terminal). Use when the user wants to start, do or fix something in a new worktree / space / workspace / session (usually handing a Claude agent a brief), open or work a PR, issue or branch in its own space, close or clean up a space or worktrees, start, stop, read or wait for a dev server (run configuration), see where a worktree stands (changes, commits, its PR's checks and review), update a branch onto main (rebase), jump to an agent or terminal, message, read or wait on another agent, show the user a plan, a Markdown file or a diff to read, comment on and approve, open a worktree in Finder or GitHub, run a project's or their own commands, update or restart Claude, or add or change such commands or project config; or mentions pal or Hyper+A."
---

# pal

`pal` detects the app it runs in (a Rex session, a herdr app space) and acts there; outside an app it falls back to this terminal. It makes worktrees with worktrunk, opens or focuses their spaces, and runs the project's and the user's commands. It starts `claude`, `codex` or `pi`, only those installed: `pal complete space new --agent --json` lists them, and a `--task` without `--agent` goes to the first. `--model <name>` and `--allow-dir <dir>` (repeatable: a folder outside the worktree) become that agent's own flags; pal refuses one the agent lacks (pi has no `--allow-dir`).

Branches:

- **Open a space with an agent and a task**: read [BRIEF.md](BRIEF.md) and follow it.
- **Open a space for the user** (no task to hand over): `pal -C MAIN space new <target> --json` for a PR, issue or branch (target below); `pal space open <path> --json` for an existing worktree, checkout or any other folder. Report.
- **Close a space, clean up worktrees**: read [CLOSE.md](CLOSE.md) and follow it.
- **Another agent in this app** (message it, read it, wait for it): `pal agent list --json` lists them (`id`, `label`, `status`: working, idle, done or blocked; `since`, when it last changed (Rex); `needs_you`; `claude_dir`, a sandboxed space's Claude config dir on the host, absent for a host space; `--dir <path> --label <text>` keep those in that directory or below and whose label contains the text). `pal agent send <id> "<text>" --json` types and submits a message (`--wait` until its turn ends, `--timeout <s>`), `pal agent read <id> --json` returns its screen (`result.text`, `--lines N`), `pal agent wait <id> --json` returns once it stops working (`--after-start` waits for the turn a message just started instead: until it has worked and stopped; it fails when no turn starts within 20 s; `--through-prompts` keeps waiting while it is blocked on a prompt or question the user answers, until it stops working and is not blocked, and then sets `needed_you: true` if it was blocked on the way; one agent only, combines with `--after-start`); `pal agent wait <id> <id>... --json` returns once the first of them does, naming it in `result.id` (no `--after-start` or `--through-prompts`). `send --wait` waits like `--after-start`. Both return early, with `status` blocked and `needs_you: true`, when the agent stops on a permission prompt or question (not with `--through-prompts`, unless it is still blocked at the timeout). `pal agent start … --json` returns the new agent's `result.id` (and `result.claude_dir` in a sandboxed space), usable directly with `agent send|read|wait` (it may still be coming up for a few seconds). The same in Rex and the herdr app. An agent on another of the user's machines: add `--on <machine>` (Rex: a `rex hosts` label; herdr app: an `hc` machine) to any pal command; it runs with the pal there and its ids.
- **Show the user a plan or a diff** (to read, comment on, approve): read [SHOW.md](SHOW.md) and follow it.
- **Jump to an agent or terminal** for the user: `pal complete go --json` lists the app's places (`label` "space / tab", `detail` with the agent's status; agents that need the user first), `pal go <value> --json` shows one.
- **Project config, run configurations, add or change commands**: read [COMMANDS.md](COMMANDS.md).
- **Anything else** (dev server, open in an app, update or restart Claude, a project or user command): run it as below.

`MAIN` is the main checkout of the repo the current directory belongs to (first entry of `git worktree list`). Existing spaces stay as they are: no rename, no new tab in them, no branch switch in the main checkout.

## Targets

Input is a GitHub **PR** URL, an **issue** URL, a branch, or a free-text **description**. A PR or issue URL of another repo than `MAIN`'s origin is its own target: `space new <url>` makes the worktree in that repo's checkout under the projects folder (`$PAL_PROJECTS`, default `~/projects`) (none there: it fails, ask where the repo lives). A branch or description for another repo: `-C <its main checkout>`.

| Input | target |
|---|---|
| PR | `pr:<n>` (a fork PR is refused: report it) |
| issue | `issue:<n>`: reuses a branch ending in `-#<n>`, else names one `<type>/<slug>-#<n>` from its labels |
| existing branch | its name (or `branch:<name>`) |
| existing worktree | not a target of `space new`: its path, with `space open <path>` (`--agent`, `--task` to start an agent in it) |
| description | `new:<type>/<slug>` (`new:` refuses a branch that exists; a bare name would take it): `<type>` is `feature`, `fix` or `tech`, unless `git -C MAIN branch -r --sort=-committerdate \| head -20` or the repo's `CLAUDE.md` shows another convention; slug lowercase kebab, about 30 characters |

A closed or merged PR: say so and ask before continuing. A description too vague to name a branch: ask one question.

## Run a command

1. **Discover.** `pal list --json` gives every command this directory can run (`commands`), each with `usage`, `args`, `steps` and `source` (built-in, user or project). `pal help <command…>` explains one.
2. **Fill arguments.** `pal complete <command…> [args so far] --json` lists the values the next argument takes (`{"arg", "candidates": [{value, title, detail}]}`). Pass `value` as given.
3. **Preview anything destructive** (`space remove`, `claude restart`, an unfamiliar project command) with `--dry-run`: it prints the steps with values filled in and changes nothing; `space cleanup` and `claude restart` also say what they would do (`result`).
4. **Run** with `--json`, and `-C <dir>` when the target worktree isn't the current directory:

```sh
pal -C ~/projects/myapp run start Staging --json
```

Done when the JSON has `"ok": true`; `result` is the command's (its last step's), and each entry of `steps` carries its own `result` and the stdout it printed (`output`). Report what the result says, not what the command name promises.

| Exit | Meaning | Next |
|---|---|---|
| 0 | done | report the results |
| 1 | a step failed | `error` and the failed step's `error` say why; steps after it did not run |
| 2 | usage: unknown command, a command this directory can't run (it says what it needs), bad or missing argument | a missing argument comes with `missing` and `candidates`: pick one, or ask the user when several fit |

Dev servers: start one early with `pal run start <config> --json` and wait for it right before you need it with `pal run wait <config> "<ready text>" --json` (default timeout 300 s, `--timeout <s>`; it fails at once if the server exits), or both at once with `run start --wait-for "<ready text>"`; `pal run logs <config> --json` returns its last 200 lines (`--lines N`, 0 for all) in `result.text`, in any app. `pal port list --json` lists the dev servers running in the project's checkouts, worktrees included (port, pid, worktree, run config; `--all` for every checkout under the projects folder); one in a sandboxed space's container also has `address` (the container's IP: it serves on `<address>:<port>`, not on localhost) and `container`, and its pid is the one inside the container. `pal port stop <port> --json` stops one on the host wherever it runs, `pal port stop <ip>:<port> --json` one in a sandbox container, and `pal port stop all --json` stops every one `port list` shows (`--everywhere` for every checkout under ~/projects, `--dry-run` to only list them).

Where a worktree stands: `pal status --json` (in `-C <worktree>`) gives its branch, uncommitted files (`changed`), commits `ahead`/`behind` the default branch, its PR (`number`, `state`: open, draft, merged or closed, `checks`: passing, failing or pending, `review`) and the run configurations running from it. A part it couldn't find out is named in `errors`.

Updating a branch: `pal branch update [worktree] --json` fetches, then rebases the worktree's branch onto `origin/<default>` (the default branch itself fast-forwards). Uncommitted changes stay, like `git pull`; it refuses only when they are in files the update changes. A rebase with conflicts is aborted, changing nothing. Both are exit 1 with the reason in `error`. `result.result` is `rebased`, `fast-forwarded` or `up to date`.

Restarting outdated Claude instances: `pal claude restart --dry-run --json` shows what it would do, `pal claude restart --json` restarts the idle ones of this app on their conversations and skips busy ones.

## Without a terminal app

`HOST` is `none` in a plain terminal (`--host` overrides detection). `pal host --json` says which: `result.host` is `rex`, `herdr-app` or `none`, `result.session` the Rex session or `null`, `result.sandbox.available` whether the `container` runtime is installed and running, `result.sandbox.configured` whether the project sets `[sandbox]`.

- `run start <config>` starts detached; its result has `pid` and `log` (under `~/.local/state/pal/logs/`). Read the log to see the server come up. `pal run stop <config>` stops a config with a port; one without needs `kill <pid>`.
- `space new` (and `switch`, `open`) returns `"cd": "<path>"` instead of a space: work there with `-C <path>` or `cd` into it.
- `space new --agent …` cannot start the agent and says so in `warning`.
