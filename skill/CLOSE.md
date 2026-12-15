# Close a space

Several stale worktrees at once: `pal -C MAIN space cleanup --dry-run --json` classifies every one (`verdict` removable or kept, with `reason`), and `pal -C MAIN space cleanup --json` removes only the removable ones, merged branches included; a `removed` item whose `reason` says `space not closed` had its worktree removed while its space stayed open. The rest of this file is the careful path for one worktree.

Shuts down a worktree's space, removes the worktree behind it and deletes its local branch when nothing would be lost. The worktree holds the real data, so it is inspected before anything is removed. This branch asks no questions: it acts on the classification below and keeps whatever would be lost, saying so in the report.

## 1. Target

Input is optional: a worktree path, a branch, a PR or issue number (matches branches like `*-#42` and worktree dirs like `*-pr-123-*`), or a space name (without the 🔒 a sandboxed space shows in front of it). None: the worktree of the current directory. Resolve it to one linked worktree of `MAIN` with `wt -C MAIN list`; several matches: list them and stop. `MAIN` itself, or a directory that is no linked worktree, has nothing to clean up: say so and stop.

The worktree of the current directory is this session's own space: closing it ends this session. The report then goes out before the teardown command, which runs last.

## 2. Inspect

Run these in parallel and keep the results for the report:

```sh
git -C <path> status --short                     # uncommitted, untracked
git -C <path> branch --show-current              # empty: detached HEAD
git -C <path> log --oneline @{upstream}..HEAD    # unpushed; without an upstream compare against the PR's headRefOid, else origin/<default>
gh pr list --head <branch> --state all --json number,state,mergedAt,url
jq -r 'select(.cwd=="<path>") | "\(.pid) \(.status)"' ~/.claude/sessions/*.json   # agents in the worktree
```

For a sandboxed space the agents' records are in `~/.local/state/pal/sandboxes/<container>/claude/sessions/`; `pal agent list --dir <path>` shows the agent's status in either case.

Classify:

- **Safe**: clean, nothing unpushed, and a merged PR or a branch contained in `origin/<default>` (`git merge-base --is-ancestor`; a squash merge shows only as the PR's `mergedAt`).
- **Open PR**: clean and pushed, PR open. The worktree goes, the branch stays.
- **At risk**: uncommitted or untracked files, unpushed commits, a branch with no PR and no remote, or a detached HEAD with commits on no branch.
- An agent in the worktree that is `busy` (other than this session): close nothing; report it.

## 3. Tear down

Safe or Open PR:

```sh
pal -C MAIN space remove <path> --json
```

It removes the worktree with worktrunk, then closes the space and the terminals in it, dev servers included. It refuses a dirty worktree, and deletes the branch only when it is merged: contained in the default branch, or the head of a merged PR (a squash merge included). Run it without `--force` (which only allows a dirty worktree) and without branch flags (`--keep-branch` keeps even a merged branch, `--delete-branch` deletes an unmerged one); a refusal (exit 1, the reason in `error`) keeps the worktree and space: report it. Done when `steps[0].result.removed` is true.

Afterwards: `git -C MAIN worktree prune`.

At risk: remove nothing, keep the space, and list what is at risk in the report. Making it safe (commit, push, stash, discard, `-f`) is the user's call.

The remote branch, the PR and the issue stay untouched.

## 4. Leftovers and report

`git -C MAIN worktree list --porcelain | grep -B2 prunable`, and worktrees whose branch has a merged PR: mention them; clean them up only when the user asks.

Report briefly: the space closed, the worktree removed or kept and why, the branch deleted or kept and why, anything left behind, other stale worktrees noticed.
