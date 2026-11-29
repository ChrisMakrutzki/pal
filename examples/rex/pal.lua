-- pal in Rex: Hyper+A opens the prompt in a floating layer over the focused pane, in its directory.
-- Add this to ~/.config/rex/init.lua (or require it from there). It expects pal at ~/.local/bin/pal.

local function focused_cwd(ctx)
  if ctx and ctx.block_id then
    local ok, p = pcall(rex.block.call, "com.superlogical.terminal", "process", { block_id = ctx.block_id })
    if ok and type(p) == "table" then
      local cwd = (p.foreground and p.foreground.cwd) or p.cwd
      if cwd and cwd ~= "" then return cwd end
    end
  end
  return os.getenv("HOME") .. "/projects"
end

-- window_of is the window holding the pane the action was run from, or nil (then Rex uses the session's active one,
-- which can be another tab than the one the key was pressed in).
local function window_of(ctx)
  if not ctx.block_id then return nil end
  local ok, d = pcall(rex.call, "session.describe_block", { session_id = ctx.session_id, block_id = ctx.block_id })
  return ok and d and d.block and d.block.window_id or nil
end

-- float runs argv in a floating layer over the focused pane's tab, in cwd; bounds are x, y, width, height as
-- fractions of the tab.
local function float(ctx, label, cwd, argv, bounds)
  rex.call("session.new_layer", {
    session_id = ctx.session_id,
    window_id = window_of(ctx),
    bounds = bounds,
    focus = true,
    layout = { block = {
      flavor = "com.superlogical.terminal.shell",
      label = label,
      options = { cwd = cwd, command = argv },
    } },
  })
end

-- pal: the command prompt for the focused pane's worktree: spaces, run configurations (each in its own
-- "run: <name>" tab of this session), project and user commands, Claude updates. prefill starts the prompt's line.
-- The layer runs on the machine that holds the session, so its shell expands $HOME there: os.getenv("HOME") is this
-- Mac's home, wrong in a remote space. PAL_REX_BLOCK is the pane the popup opens over: what pal acts for, e.g. the
-- pane a diff viewer splits ($REX_BLOCK is the popup's own block).
local function pal_action(name, title, prefill)
  rex.action{
    name = name,
    title = title,
    run = function(ctx)
      local cwd = focused_cwd(ctx)
      local argv = { "/usr/bin/env", "PAL_REX_BLOCK=" .. (ctx.block_id or ""),
        "/bin/sh", "-c", 'exec "$HOME/.local/bin/pal" "$@"', "pal",
        "--popup", "--host", "rex", "--session", ctx.session_id, "-C", cwd }
      if prefill then
        table.insert(argv, "--prefill")
        table.insert(argv, prefill)
      end
      float(ctx, "pal", cwd, argv, { 0.2, 0.15, 0.6, 0.6 })
    end,
  }
end

pal_action("pal", "pal: command prompt…")
rex.bind("ctrl+alt+shift+cmd+a", "pal") -- Hyper+A
