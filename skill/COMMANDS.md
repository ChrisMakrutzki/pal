# Project config and commands

## Where they live

- **Project**: an untracked `.pal/config.toml` in the main checkout. Worktrees that pal makes link `.pal` to it (one the branch commits is ignored), and `~/.config/git/ignore` ignores it; Scripts kept in `.pal/scripts/` are reached as `"$PAL_MAIN/.pal/scripts/x.sh"`.
- **User**: `~/.config/pal/commands/*.toml` (or `$XDG_CONFIG_HOME/pal/commands`); `[[commands]]` tables only. When the folder or a file in it is a symlink, edit the file it points to.

A project command replaces a user one of the same name, which replaces a built-in. After an edit, run `pal list`: a broken command is left out with a `warning:` line on stderr saying why. Done when it is listed and its `--dry-run` shows the steps you meant.

```toml
issues_repo = "owner/repo"      # where the user's assigned issues live; default: the repo itself

[[tabs]]                        # extra tabs of a new space, command optional
name = "build"
command = "npm run watch"

[[run]]                         # run configurations: pal run start / stop / list
name = "Staging"
command = "npm start"
port = 4200                     # fixed, shared by all worktrees; or:
# port_file = ".dev-server-port"  # a file in the worktree holding the port the command picked

[[commands]]                    # commands of their own: below (there are no [[actions]] any more: a command with one sh step)

[[keys]]                        # the prompt's keys on a suggested value: below
```

## Run configurations

A run configuration runs in a `run: <name>` tab of the current space; its port is freed first, also when another worktree's server holds it. One with a port is a server: in Rex and the herdr app its tab closes when it stops, or stays with the exit code until Enter when it fails. Without an app it runs detached with a log.

```sh
pal run list --json                # names, commands, ports, whether each is running
pal run start <name> --json        # start or restart it in its tab
pal run start <name> --wait-for "<text>" --json   # … and return once its new output shows text
pal run logs <name> --json         # its last 200 lines (--lines N)
pal run stop <name> --json         # ctrl+c in the terminal that runs it
```

The user's dev-server rules in CLAUDE.md still hold: one server per fixed port across worktrees; `pal run start` frees the port itself by stopping the other one.

## Commands

A command is a `[[commands]]` table: a name of one or more words, a description, arguments and steps.

```toml
[[commands]]
name = "pr review"
description = "open a PR in its own space with claude reviewing it"
requires = ["github"]
steps = [
  'space.open pr:$pr --agent claude --task "Review PR #$pr against main"',
]
[[commands.args]]
name = "pr"            # letters, digits, _; a flag spells it --like-this
complete = "pr"
description = "the PR to review"
```

### Requirements

`requires` lists what the command needs from where it runs: `repo` (a git repository), `github` (its origin is on GitHub), `run` (the project has `[[run]]`), `app` (Rex or the herdr app). Elsewhere the command is hidden from `pal list` and the prompt, and running it is a usage error naming what is missing.

`confirm = true` makes the prompt show the command's steps and wait for a second enter before running it, for commands that remove or stop something (the built-in `space remove`, `space cleanup` and `port stop` have it). The CLI runs it at once.

### Arguments

Positional in order, unless `flag = true` (`--name value`; pal's own `--host`, `--session`, `--json`, `--dry-run`, `--detach`, `--popup` and `--help` are taken); `bool = true` on a flag makes a switch whose value is `true` or `false`. `optional = true` or a `default` (may use `$WORKTREE` and the other context variables) makes one optional; required ones come first. `repeat = true` on a flag that takes a value lets it be given more than once; the values reach a step joined by newlines. `rest = true` on the last positional one makes it text that takes the words after it too, so a message needs no quotes (`agent send <agent> <text…>`).

Values come from `complete`: `target` (pr:N, issue:N, branches: what `space new` takes), `pr`, `issue`, `branch`, `worktree` (this project's), `checkout` (any project's worktrees and main checkouts), `dir` (folders, browsed as typed), `folder` (a checkout, or any folder once a path is typed: what `space open` takes), `project`, `run`, `port`, `agent`, `place`, or `enum` with `options = [...]`. `options_command` is a shell command printing `value<TAB>detail` lines and works with any of them.

### Steps

`pal list --steps` lists the built-in steps and their usage; an option a step doesn't have is a warning when the file is read. In a step's words, `$name`, `${name}` and `$1`… are the arguments, plus the context: `$DIR`, `$WORKTREE`, `$MAIN`, `$HOST`, `$BRANCH`, `$PORT` (the worktree's first run configuration's port, from `port` or `port_file`), `$ISSUES_REPO`, and `$PR` (the branch's PR number, asked of GitHub only when a step uses it). As in sh, `${name:-word}` is word when name is empty, `${name:+word}` word when it is set, and `${name:?message}` stops the command with message when it is empty, e.g. `open.url "https://localhost:${PORT:?no dev server port yet}"`; inside a step, single quotes keep `$` literal and double quotes group words and expand. (On a command line the shell or the prompt has already done the quoting, so values arrive as typed.)

`sh <script>` and `set <NAME> <script>` take the rest of the line as a shell script, run in the worktree: the shell expands it, with every variable in its environment (and `$PAL_MAIN`, the main checkout), the positional arguments as `$1`…. `set` keeps the script's output in `$NAME` for later steps; `space.open` sets `$SPACE` and `$SPACE_BRANCH`.

Steps run in order and stop at the first failure.

### Keys

A `[[keys]]` table gives the prompt a key that runs a command on the selected suggestion of one kind (the `complete` kinds above; a `target` row is a `pr`, `issue` or `branch`). The footer names it while such a row is selected.

```toml
[[keys]]
kind = "pr"
key = "ctrl+g"                  # ctrl+ a letter; a b c e f h i j k m n p u w are the prompt's own
name = "review"
command = "pr review $id"       # $value is the row's value (pr:12), $id that without its prefix (12)
# fill = true                   # only put the line in the prompt, to run with enter
```

It runs at once, or for a command with `confirm` asks first. One with the kind and key of a built-in key replaces it.
