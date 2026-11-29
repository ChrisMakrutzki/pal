// pal over the focused pane, as a herdr app mod: link this folder to ~/.config/herdr-app/mods/pal and bind a key to it.
// The herdr app starts terminals only as tabs or splits, and a terminal in an overlay
// (openOverlay dialog or window, terminal.peek) never gets the keyboard: pane.focus can't reach it. So this mod starts
// pal as a hidden herdr-core terminal and shows it in the focused pane in place of the pane's own (terminal.show),
// which keeps the keyboard; the pane goes back to its own terminal when pal exits. Without a focused pane (a mod
// pane has none) it peeks instead. The mod's own overlay is a one-pixel launcher that closes as soon as pal is up.
// props().prefill starts pal's line, for a mod that opens this one with it (keys can't pass arguments to mod.open).
import { View, div } from "gpui-kit";
import { hc, focused, closeOverlay, props, home, notify, run, spaces, terminals } from "herdr";

const PAL = () => home() + "/.local/bin/pal";

export default class Pal extends View {
  init(_p, cx) {
    const overlay = props()?.overlay;
    const prefill = props()?.prefill ?? "";
    cx.spawn(async (cx) => {
      try {
        await open(cx, prefill);
      } catch (e) {
        notify({ title: "pal", body: String(e?.message ?? e), level: "error" });
      } finally {
        if (overlay) closeOverlay(overlay);
      }
    });
  }
  render() {
    return div();
  }
}

// open starts pal in the focused terminal's folder, told the space, tab and pane it opens over (a hidden terminal is
// in none: pal's run tabs go there, and a viewer it opens splits that pane), then shows it once the app knows it.
async function open(cx, prefill) {
  const f = focused();
  const cwd = f?.cwd ?? spaces().find((s) => s.active)?.folder ?? home();
  const argv = ["/usr/bin/env", `PAL_HERDR_SPACE=${f?.space ?? ""}`, `PAL_HERDR_TAB=${f?.tab ?? ""}`,
    `PAL_HERDR_PANE=${f?.pane ?? ""}`, PAL(), "--popup", "--host", "herdr-app", "-C", cwd];
  if (prefill) argv.push("--prefill", prefill);
  const r = await hc(["run", "--bg", "--json", "--no-parent", "--rm", "--cwd", cwd, "--", ...argv]);
  if (r.code !== 0) throw new Error(r.stderr.trim() || "hc run failed");
  const address = JSON.parse(r.stdout).address;
  if (!address) throw new Error("hc run: no terminal address in " + r.stdout);
  for (let i = 0; i < 40 && !terminals().some((t) => t.address === address && t.state === "live"); i++) await cx.sleep(50);
  if (f?.pane) run("terminal.show", { terminal: address, pane: f.pane });
  else run("terminal.peek", { terminal: address });
}
