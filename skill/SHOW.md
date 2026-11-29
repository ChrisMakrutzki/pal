# Show the user a plan or a diff

`pal doc show` and `pal diff show` open a viewer in a pane to the right of this terminal (the herdr app falls back to a new tab named `diff` or `doc: <file>` when it can't split). With `--wait` the user comments on lines there and closes it with a verdict, which is the command's result.

| Moment | Command |
|---|---|
| A plan, a design or notes the user should read before you build | write it to a Markdown file, then `pal doc show <file> --wait --json` |
| Work is done and the user should look at it | `pal diff show --wait --json` (`branch` for everything the branch changed, a commit or `a..b` for just that; `pal help diff show`) |
| Something to read, no answer needed | the same without `--wait`: the viewer is read-only and the command returns at once |

## 1. Show

Run the `--wait` command with the Bash tool's `run_in_background: true`: a review takes as long as the user takes, longer than a foreground command may run. Tell the user in one line what is open beside them, and end the turn; the result arrives when they close the viewer.

A shown document is reread every 2 seconds, so an edit to the file appears in the open viewer.

Exit 1 with `the diff is empty` means there is nothing to review: say so. Exit 1 with `the viewer failed: <why>` means the viewer could not show it or broke off: fix what it names (a scope, a path) and show it again.

`--timeout <s>` gives up after that long, and so does stopping the waiting command: the viewer stays open, telling the user nobody waits any more, so ask for the verdict in the chat.

## 2. Act on the verdict

`result.verdict` and `result.comments` (`id`, `path`, `line`, `end` for a range, `code`: the commented lines, `text`; `side: "-"` means `line` counts the old file's lines, the code was removed; `line` follows its `code` as the file changes while the viewer is open):

| Verdict | Meaning | Next |
|---|---|---|
| `approved` | go ahead | take the comments in as notes, then continue. An approved diff is reviewed work; a commit stays the user's ask |
| `changes` | the comments come first | check each comment's premise against its `code`, change the plan or the code, or answer why not; then show it again |
| `closed` | read, no verdict given | neither a yes nor a no: ask in the chat what they decided |

Done when every comment id is answered in the chat as fixed (and how) or not (and why), and after `changes` the new version has been shown.
