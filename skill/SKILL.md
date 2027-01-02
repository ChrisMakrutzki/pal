---
name: pal
model: sonnet
description: "Use `pal` in Rex for worktree spaces, dev servers and showing the user a plan or diff to review. Use when the user wants to start, do or fix something in a new worktree / space / session (usually handing an agent a brief), open or work a PR, issue or branch in its own space, close or clean up spaces or worktrees, start, stop, read or wait for a dev server (run configuration), see where a worktree stands (changes, commits, its PR's checks and review), update a branch onto main (rebase), jump to a terminal, show the user a plan, a Markdown file or a diff to comment on and approve, run a project's or their own commands, update or restart Claude, or add or change such commands or project config; or mentions pal or Hyper+A."
---

# pal

`pal` works in Rex: a space is a Rex session. It makes worktrees with worktrunk, opens or focuses their spaces, runs the project's and the user's commands, and shows the user plans and diffs to review. It starts `claude`, `codex` or `pi` in a new space, only those installed: `pal complete space new --agent --json` lists them, and a `--task` without `--agent` goes to the first. `--model <name>` and `--allow-dir <dir>` (repeatable: a folder outside the worktree) become that agent's own flags; pal refuses one the agent lacks (pi has no `--allow-dir`). Outside Rex, what acts in Rex (spaces, run tabs, `go`, `port stop`, `claude restart`, the viewers' pane beside this terminal) fails with `needs Rex`; the rest works.

Everything Rex does by itself goes through the `rex` CLI, not pal: reading a terminal's output, typing into it, other machines (`rex -S HOST`).

Branches:

- **Open a space with an agent and a task**: read [BRIEF.md](BRIEF.md) and follow it. Starting an agent with a role: see Roles below.
- **Open a space for the user** (no task to hand over): `pal -C MAIN space new <target> --json` for a PR, issue or branch (target below); `pal space open <path> --json` for an existing worktree, checkout or any other folder. Report.
- **Close a space, clean up worktrees**: read [CLOSE.md](CLOSE.md) and follow it.
- **Show the user a plan or a diff** (to read, comment on, approve): read [SHOW.md](SHOW.md) and follow it.
- **Jump to an agent or terminal** for the user: `pal complete go --json` lists Rex's terminals (`label` "space / tab", `detail` with the agent's status; agents that need the user first), `pal go <value> --json` shows one.
- **Project config, run configurations, add or change commands**: read [COMMANDS.md](COMMANDS.md).
- **Anything else** (dev server, update or restart Claude, a project or user command): run it as below.

`MAIN` is the main checkout of the repo the current directory belongs to (first entry of `git worktree list`). Existing spaces stay as they are: no rename, no new tab in them, no branch switch in the main checkout.

## Roles

A role is a Markdown file whose text (after an optional frontmatter) pal appends to the agent's system prompt. The user's are `~/.config/pal/roles/<name>.md` (`$XDG_CONFIG_HOME/pal/roles` when set), a project's `.pal/roles/<name>.md` in its main checkout; the name is the file name without `.md`, and a project role replaces a user role of the same name. The frontmatter gives defaults (`agent`, `model`, `where`) and a `description`. pal ships none: no files, no roles.

- List: `pal -C MAIN role list --json`. `result` is an array of `{name, description, agent, model, where, file}` (`description`, `agent`, `model` and `where` left out when empty; `[]` when there are none). A role file that fails to parse fails the whole list, with `error` naming the file.
- Start: `pal space open --role <name> [--task …] --json` or `pal -C MAIN space new <target> --role <name> … --json`; with `--role` the dir or target may be left out for the role's `where`. `--agent claude@<name>` is `--agent claude --role <name>`; both with different roles is a usage error.
- `where`: a directory (absolute or `~/…`) opens or focuses that folder's space as `space open <dir>` does; `here` opens a new tab in the current space, in this worktree (needs Rex); `worktree` or none needs a target, as without a role (exit 2 with `missing`). A target on the command line beats `where`.
- Defaults: the agent is `--agent`, else the role's `agent`, else the first installed; `--model` beats the role's `model`. Only claude takes a role for now; pal refuses one for codex or pi.
- The agent's tab is labelled with the role's name, and its terminal has `PAL_ROLE=<name>`. `pal claude restart` keeps the role, reading its file again as it is now; a role file that is gone resumes the claude without it, and the report says `role <name> dropped: …`.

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

Dev servers: start one early with `pal run start <config> --json` and wait for it right before you need it with `pal run wait <config> "<ready text>" --json` (default timeout 300 s, `--timeout <s>`; it fails at once if the server exits), or both at once with `run start --wait-for "<ready text>"`; `pal run logs <config> --json` returns its last 200 lines (`--lines N`, 0 for all) in `result.text` (its tab's screen and history). `pal port list --json` lists the dev servers running in the project's checkouts, worktrees included (port, pid, worktree, run config; `--all` for every checkout under the projects folder), `pal port stop <port> --json` stops one wherever it runs, and `pal port stop all --json` stops every one `port list` shows (`--everywhere` for every checkout under ~/projects, `--dry-run` to only list them).

Where a worktree stands: `pal status --json` (in `-C <worktree>`) gives its branch, uncommitted files (`changed`), commits `ahead`/`behind` the default branch, its PR (`number`, `state`: open, draft, merged or closed, `checks`: passing, failing or pending, `review`) and the run configurations running from it. A part it couldn't find out is named in `errors`.

Updating a branch: `pal branch update [worktree] --json` fetches, then rebases the worktree's branch onto `origin/<default>` (the default branch itself fast-forwards). Uncommitted changes stay, like `git pull`; it refuses only when they are in files the update changes. A rebase with conflicts is aborted, changing nothing. Both are exit 1 with the reason in `error`. `result.result` is `rebased`, `fast-forwarded` or `up to date`.

Restarting outdated Claude instances: `pal claude restart --dry-run --json` shows what it would do, `pal claude restart --json` restarts the idle ones in Rex on their conversations and skips busy ones. Add `--force` to restart every idle one, also those on the installed version, e.g. after a skill, plugin, settings or CLAUDE.md change (busy ones are still skipped); each restarted one says why: `(outdated)` or `(forced)`.
