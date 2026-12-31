# Simple Nvim Editor

A simple, fast, native Neovim GUI written in [Go](https://go.dev/), using the
[Gio](https://gioui.org) UI toolkit with a minimalist design.

SimpleNvimEditor gives you the Neovim you already know in a lightweight GUI
that works across macOS, Linux, and Windows. It keeps the interface focused on
your editor while adding native windows, GPU rendering, and practical desktop
features.

## What it offers

- **Your Neovim setup.** Runs a real `nvim` process through `nvim_ui_attach`,
  so your configuration, plugins, and workflows come along.
- **Easy-to-find windows.** An innotative, color-grouped, numbered Dock and taskbar icons help
  you pick out the right instance when you have many editors open. See
  [Dock and taskbar icon color](#dock-and-taskbar-icon-color).
- **Know when your AI agent is done.** Run Copilot CLI, Claude Code, or
  another agent in a `:terminal` and switch to other work. When the agent
  finishes or needs an answer, the Dock icon keeps bouncing with a badge
  (macOS), the taskbar button flashes (Windows), or the window is marked
  urgent (Linux) until you come back. This works through tmux and ssh too, and
  the included [agent-bell.py](tools/agent-bell/agent-bell.py) hook script
  works on all three OSes. See [Agent bell setup](docs/agent-bell-setup.md).
- **Native, cross-platform rendering.** Gio draws the window on macOS, Linux,
  and Windows with GPU acceleration and Nerd Font support.
- **Accurate editor layout.** Multigrid rendering places splits and floating
  windows (such as completion popups) where Neovim puts them. Cursor shapes
  update with Neovim's mode.
- **Familiar input.** Keyboard, mouse, scroll wheel, and voice dictation input
  work with Neovim. Drag files into the window to open them, or Cmd-click
  (macOS) or Ctrl-click (Linux and Windows) visible HTTP and HTTPS links to
  open them in your browser.
- **Simple configuration.** An optional `config.toml` lets you choose your font
  and Neovim launch settings, or turn on an optional per-window
  [scrollbar](#scrollbar).
- **More ways to work.** Run a terminal with
  `simplenvim --maximized -- -c term -c startinsert`, or use Neovim's diff mode
  as a GUI diff tool.

No bundled plugin marketplace or telemetry: just a focused home for Neovim.

## Typical usage
### Text editor
![image](./docs/images/text-editor.jpg)

### IDE
(With LSP On)

![image](./docs/images/ide.jpg)

### Terminal
![iimage](./docs/images/terminal.jpg)

### Diff tool
![image](./docs/images/diff-tool.jpg)

### Github PR review tool 
(With gh cli and https://github.com/kgfly/gh.nvim)
![image](./docs/images/git-pr-review.jpg)

## Installing

Grab a build for your platform from the
[Releases page](https://github.com/kgfly/SimpleNvimEditor/releases).
Nightly pre-releases are built from `main`.

Neovim 0.9+ must be installed and on your `PATH` — this is a GUI *for*
Neovim, not a copy of it.

### Linux: `.deb` / `.rpm`

Install the downloaded package with an explicit path (the leading `./`
matters — without it, apt looks for a *package named* `simplenvim_...`):

```sh
sudo apt install ./simplenvim_<version>_linux_amd64.deb   # Debian/Ubuntu
sudo dnf install ./simplenvim_<version>_linux_amd64.rpm   # Fedora/RHEL
```

If apt prints:

```
Notice: Download is performed unsandboxed as root as file '...' couldn't be
accessed by user '_apt'. - pkgAcquire::Run (13: Permission denied)
```

nothing is wrong with the package. Apt drops privileges to the unprivileged
`_apt` user to copy the file, and that user can't traverse a private home
directory such as a `0700` `~/Downloads`. Apt falls back to running as root
and the install still succeeds — it is a notice, not an error.

To silence it, install from a world-traversable directory instead:

```sh
cp simplenvim_<version>_linux_amd64.deb /tmp/
sudo apt install /tmp/simplenvim_<version>_linux_amd64.deb
```

Prefer this over loosening the permissions on your home directory.

### First launch: unsigned builds

Releases are **not code-signed**, where signing requires a paid Apple developer
account and a paid Windows certificate. All installation packages are built exclusively by the GitHub CI/CD
pipeline.

- **macOS** — right-click the app and choose *Open*, or:
  ```sh
  xattr -c /Applications/SimpleNvimEditor.app
  ```
- **Windows** — on the SmartScreen prompt, click *More info* → *Run anyway*.

Every release does carry
[GitHub build provenance](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations),
so you can cryptographically confirm a download really was built by this
repo's CI:

```sh
gh attestation verify <downloaded-file> -R kgfly/SimpleNvimEditor
```

## Configuration

SimpleNvimEditor reads an optional TOML configuration file from your OS's
standard config directory. It's entirely optional — sane defaults apply
if it's missing, or if any field is left out:

| OS | Path |
|---|---|
| Linux | `~/.config/simplenvimeditor/config.toml` |
| macOS | `~/Library/Application Support/simplenvimeditor/config.toml` |
| Windows | `%AppData%\simplenvimeditor\config.toml` |

```toml
[editor]
font_size = 14
font_family = "monospace"  # set to your preferred font, e.g. "Hack Nerd Font Mono"
alt_is_meta = true         # send Alt/Option chords to Nvim as <A-...>
title_prefix = false       # prefix the window title with color + number, e.g. "re1 "
scrollbar = false          # per-window scrollbar: click to jump, drag to scroll
scrollbar_width = 0        # scrollbar width in points; 0 = automatic
attention_on_bell = false  # bounce/flash the Dock/taskbar icon on a bell while unfocused
always_notify = false     # allow explicit Dock/taskbar alerts even while focused

[nvim]
command = "nvim"           # path or PATH-resolved name
extra_args = []            # extra args passed straight to nvim
```

You don't need to create this file to get started — the defaults shown
above are exactly what's used if it's absent.

### `alt_is_meta`

This setting is only meaningful on macOS, where Option is a composing key:
Option-a types `å` and Option-Shift-a types `Å`. Keeping the default `true` means those
chords go to Nvim so `<A-a>` and `<A-A>` mappings fire. Set it to `false`
if you would rather type composed characters than use Option as Meta.

On Linux and Windows, Alt is already a pure command modifier and never
produces text, so this setting has no effect there.

### `scrollbar`

Set `scrollbar = true` to draw a thin scrollbar at the right edge of every
Neovim window whose content doesn't fit. That includes splits, file trees,
and terminal buffers. A vertical or horizontal split gets one bar per
window. The bar measures screen rows, so a wrapped line taller than the
window (even a one-line file) gets a bar and can be scrolled through. For
buffers over about 1 MB, or with Neovim older than 0.10, it measures lines
instead.

- Click the track to jump to that position.
- Drag the thumb to scroll.
- Dragging a terminal that's in Terminal mode switches it to Normal mode so
  the view can move.

The bar never covers text: it sits in the column just right of its window,
which is the split's vertical separator or, for the rightmost window, a
column reserved at the right edge of the editor while the setting is on.
Its colors come from your color scheme. Mouse clicks on the bar go to the
scrollbar and never reach Neovim (including the separator under it).
Floating windows don't get a bar. The default is `false`.

`scrollbar_width` sets the bar's width in points (pixels on a standard
display, two pixels each on a Retina/2x one). It can't exceed one
character cell, so larger values are capped. When it's left out or set
to `0`, the bar is two thirds of a cell wide and follows the font size.
With the default font at size 14 that's 5 px on a standard display and
11 px on a Retina one.

### `attention_on_bell`

Set `attention_on_bell = true` to have the window ask for attention when
Neovim rings the bell while the window isn't focused. The typical use is
an AI coding agent (Copilot CLI, Claude Code, and similar) running in a
`:terminal`: when the agent finishes a task it rings the terminal bell
(`\a`), and you see it even if you're working in another app. The default
is `false`.

| OS | What happens | When it stops |
|---|---|---|
| macOS | The Dock icon keeps bouncing and shows a `●` badge | Both stop when you switch to the window |
| Windows | The taskbar button flashes, then stays highlighted | When the window comes to the foreground |
| Linux (X11) | The window is marked urgent (taskbar or dock highlight, depending on the desktop) | When you focus the window |
| Linux (Wayland) | An xdg-activation request; most compositors highlight the window | Compositor-defined, usually when you focus it |

**Neovim must pass terminal bells through.** Neovim's default is
`belloff=all`, which drops every bell. Remove `term` from it, for
example in `init.lua`:

```lua
vim.opt.belloff = "backspace,cursor,complete,copy,ctrlg,error,esc,ex,hangul,lang,mess,showmatch,operator,register,shell,spell,wildmode"
```

Any non-terminal bell that `belloff` lets through (for example `error`)
also triggers attention. Neovim older than 0.11 ignores `belloff` for
terminal bells and always passes them through.

**The program in the terminal must ring the bell.** AI agent CLIs need
a task-done hook for that. [agent-bell.py](tools/agent-bell/agent-bell.py)
is a hook script that rings the agent's terminal bell on macOS, Linux,
and Windows. It also works through tmux and ssh. See
[Agent bell setup](docs/agent-bell-setup.md) for the full guide:
installing the script, hooks for Copilot CLI, Claude Code, code-puppy,
and OpenAI Codex, tmux and ssh, optionally flashing the Neovim tab and tmux
window that hold the agent, and troubleshooting.

### `always_notify`

Set `always_notify = true` to let your Neovim config request attention even
while the editor is focused, for example when an agent finishes in another
tab. The default is `false`. This is independent of `attention_on_bell`
and does not change how ordinary bells are handled.

When enabled, SimpleNvimEditor defines the Lua function
`simplenvim_attention(true)` to raise the alert and
`simplenvim_attention(false)` to clear it. The
[agent bell setup](docs/agent-bell-setup.md#6-optional-flash-the-neovim-tab-and-tmux-window)
includes a snippet that calls it on completion. On macOS, the icon hops
inside its Dock tile while the app is active and switches to a native
bounce when you switch away. On Windows, the taskbar button flashes.
On Linux, whether a focused window shows an alert depends on the desktop.

## Command-line arguments

Use `--maximized` to start with a maximized window, or `--nvim <path>` to use
a specific Neovim executable. `--version` (or `-v`) prints the version and
exits; on macOS, where the app is usually not on `$PATH`, the version is also
shown under **SimpleNvimEditor → About SimpleNvimEditor**. Inside a running
editor, `:SnvimCheckVersion` prints the current installed version, the latest
official release, and the latest nightly build on GitHub. File arguments are
forwarded to Neovim. Put `--` before Neovim
flags or commands so SimpleNvimEditor does not interpret them as its own
options:

```sh
simplenvim --maximized -- -c term -c 'edit ~/todo.txt'
```

## Dock and taskbar icon color

Q: when you have 3 instances running as text editor, 3 instances running as IDE,  3 instances running as diff tool,
3 instances running as terminal, 3 instances runninng as pr review tool, how do you find which is for what?

A: the dock or taskbar icon color tells them
apart. The "S" stays the same and only the background changes:

On Mac dock:

![image](./docs/images/grouped-numbered-taskbar-mac.png)

On Linux/Windows taskbar:

![image](./docs/images/grouped-numbered-taskbar.jpg)

- **Black** is the default.
- **Any other color** can be chosen by setting `SIMPLENVIM_BG_<COLOR>` before
  the app starts. The value doesn't matter and the name is case-insensitive:

  ```sh
  SIMPLENVIM_BG_RED=1 simplenvim ~/test.txt
  ```

  The available colors are `BLUE`, `GREEN`, `YELLOW`, `RED`, `ORANGE`,
  `PURPLE`, `PINK`, `BROWN`, `BLACK`, `WHITE` and `GRAY`.

Editors with the same color are also numbered: the first shows the plain
icon, the 2nd to 9th show a big "2" to "9" with a small "s" in the corner
instead of the "S", the 10th to 99th show just the two digits "10" to "99",
and the 100th and later show the plain icon again. A new editor takes the
lowest free number, and a number is freed as soon as its editor exits, even
if it is killed.

Editors started without `SIMPLENVIM_BG_*` use the default black icon and are
not numbered. To number them too, set `SIMPLENVIM_BG_DEFAULT`, which (like
`SIMPLENVIM_BG_BLACK`) joins the numbered black group:

```sh
SIMPLENVIM_BG_DEFAULT=1 simplenvim ~/test.txt
```

To tell them apart in window title bars too, set `title_prefix = true` under
`[editor]` in `config.toml`. The title of a numbered editor then starts with
a two-letter color code and its number, e.g. `re1 term: ~/src` for the first
red editor (`re ` without a number from the 100th on). Before Neovim sets a
title, the window shows `re1 SimpleNvimEditor`. The codes are `bu` blue, `gn`
green, `ye` yellow, `re` red, `or` orange, `pu` purple, `pi` pink, `br`
brown, `bk` black, `wh` white and `gy` gray. Editors without
`SIMPLENVIM_BG_*` keep their plain title. The prefix also shows wherever the
OS shows the window title, such as the taskbar, Alt-Tab and Mission Control.

To change the number of a running editor, run `:SnvimSlot <n>` in it,
e.g. `:SnvimSlot 4` The number must be 1 to 99. The icon and title prefix switch to the new
number, the color stays the same, and the old number is freed right away. A number another editor of the same color already uses is refused.
`:SnvimSlot` alone shows the current number and the free ones (runs
shortened, e.g. `1 2 4-99`), and Tab after `:SnvimSlot ` completes the
free numbers. Editors without `SIMPLENVIM_BG_*` aren't numbered, so
`:SnvimSlot` only reports that. If your own config already defines
`:SnvimSlot`, yours is kept.

To check the version of the running editor, the latest official release, and
the latest nightly build published on GitHub, run `:SnvimCheckVersion`:

```
:SnvimCheckVersion
SnvimCheckVersion: current version 1.2.3; latest official release v1.3.0; latest nightly build nightly-20261230
```

It works on Linux, macOS, and Windows.

To update to the latest official release, run `:SnvimUpdate`. To update to the
latest nightly pre-release for testing, run `:SnvimUpdateNightly`. Both ask
for confirmation, download the matching package for your OS and architecture,
verify its SHA-256 checksum, and install it. They can replace each other's
install in either direction: `:SnvimUpdate` can replace a nightly build with
the official release, and `:SnvimUpdateNightly` can replace an official
release with the latest nightly. On Linux, installing a nightly over an
official release is handled as a package downgrade.

On Linux and macOS the running editor keeps its current version until
restarted. On Windows all SimpleNvimEditor windows are closed gracefully one
at a time first, so any unsaved buffers still show Neovim's normal save
prompt. If any window cancels that prompt, the update is aborted. After the
Windows installer finishes, SimpleNvimEditor is relaunched.

To start an editor with a given number, pass `--slot <n>`. If another editor
of the same color already has that number, it exits with an error instead of
opening. `--check-slot <n>` only checks: it exits 0 if `--slot <n>` would
succeed now, else prints why and exits 1. Both need `SIMPLENVIM_BG_*` set:

```sh
SIMPLENVIM_BG_RED=1 simplenvim --slot 4 ~/test.txt
```

Platform notes:

- **macOS:** the Dock icon changes while the app runs. A pinned Dock tile
  shows the default icon when the app isn't running.
- **Windows:** each color and number gets its own taskbar group, and
  `:SnvimSlot` moves the window to the group of its new number.
- **Linux:** icons other than plain black need the icons and hidden `.desktop`
  entries installed by the `.deb`, `.rpm` or Arch package, because docks and
  panels look them up by app ID (`simplenvim-<color>[-<number>]`). On X11 the
  window icon itself also changes, so window-icon taskbars such as
  xfce4-panel and IceWM show it even without the package. On Wayland an open
  window's app ID can't change, so `:SnvimSlot` changes only the title
  prefix there. On FreeBSD and OpenBSD editors aren't numbered.

## Reporting issues

If an issue of yours was closed but the problem isn't actually fixed, comment
`/reopen` on it. A bot reopens it automatically: no write access is needed, and
you don't have to wait for a maintainer.

This only works on issues **you** opened, and `/reopen` must start the comment.

## Developer Documentation

- [`docs/developer.md`](docs/developer.md) — everything about building,
  running, testing, and contributing.

## Maintainer
Maintainers are welcome. If you want to be a maintainer, please let me know by raising a github issue.

## License

MIT — see [LICENSE](LICENSE).
