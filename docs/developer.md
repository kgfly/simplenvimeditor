# Developer Guide

This is the practical "how do I build, run, and test this thing" doc.

SimpleNvimEditor (`simplenvim`) is a Go program that spawns a real `nvim` process
and renders it with [Gio](https://gioui.org), a GPU-accelerated, immediate-mode
GUI toolkit. Gio compiles to a normal Go binary on Linux, macOS, and Windows,
but — like any GUI toolkit that talks to the OS windowing system — it needs a
small amount of platform tooling to *compile* on each OS. This doc covers
that setup once per machine; after that, `go build` is all you need.

**Repo layout:** the Go module (all source, tests, `go.mod`, `go.sum`) lives
under [`src/`](../src). Docs live in `doc/` (this file, plus
[`ci-cd-setup.md`](ci-cd-setup.md) for how PR checks / nightly / release
builds are wired up). Every `go` command below assumes you've `cd`ed into
`src/` first.

**Patched Gio:** `src/go.mod` replaces `gioui.org` with a copy of Gio v0.10.3
in [`src/third_party/gio`](../src/third_party/gio), carrying several fixes that
upstream doesn't have yet (including Windows pointer event classification and
implicit pointer capture, which keep mouse drag selection aligned in the
client area). In `app/os_windows.go`, `WM_SYSCHAR` and
`WM_SYSCOMMAND`/`SC_KEYMENU` are consumed instead of falling through to
`DefWindowProc`: `TranslateMessage` turns every Alt chord into a `WM_SYSCHAR`,
and default processing answers it with the system alert sound (the beep heard
on Alt+v to split) or with an activation of the window menu, which does not
exist here because Alt is a plain modifier. Also in `app/os_windows.go`,
`altChordName` asks the keyboard layout for the glyph an Alt chord is named
after (`MapVirtualKeyEx`/`ToUnicodeEx`, via `app/internal/windows.KeyChar`),
because the virtual-key table only knows unshifted names: the `=` key is
`VK_OEM_PLUS`, which was always reported as `+`, so Alt+= (next tmux window)
arrived as `<A-+>` and ran the Alt+Shift+= mapping (move tmux window right)
instead. In `app/os_wayland.go`, `gio_onKeyboardModifiers`
passes the Wayland layout `group` only as xkb's locked layout. Upstream passes
it in all three slots, which selects the wrong keyboard layout on keymaps with
three or more layouts (for example, typing `mmm` showed non-English text over
TeamViewer to a Wayland host). To upgrade Gio, copy the new module version
from `$(go env GOMODCACHE)/gioui.org@vX.Y.Z` over this directory, re-apply those
patches, and bump the `require` line in `go.mod`.

## Prerequisites (all platforms)

- **Go 1.26+** — <https://go.dev/dl/> (the exact minimum is whatever
  `src/go.mod` declares; CI reads it from there rather than pinning a
  second copy of the version)
- **Neovim 0.9+** on your `PATH` (or pass `-nvim /path/to/nvim`) —
  <https://github.com/neovim/neovim/wiki/Installing-Neovim>

Everything else below is what your OS needs so that `cgo` can compile Gio's
windowing/GPU backend.

##  Linux

Gio's Linux backend uses `cgo` to talk to X11/Wayland and EGL/Vulkan, so you
need the corresponding `-dev` packages and `pkg-config` installed *before*
building. `go build` will fail with a `pkg-config ... was not found` error
listing exactly what's missing if you skip this.

**Debian / Ubuntu:**

```sh
sudo apt-get update
sudo apt-get install -y \
    pkg-config \
    libx11-dev libx11-xcb-dev libxkbcommon-dev libxkbcommon-x11-dev \
    libxcursor-dev libxfixes-dev \
    libwayland-dev \
    libgl1-mesa-dev libvulkan-dev
```

**Fedora:**

```sh
sudo dnf install -y pkg-config \
    libX11-devel libxkbcommon-devel libxkbcommon-x11-devel \
    libXcursor-devel libXfixes-devel \
    wayland-devel \
    mesa-libGL-devel vulkan-loader-devel
```

**Arch:**

```sh
sudo pacman -S --needed pkgconf libx11 libxkbcommon libxkbcommon-x11 \
    libxcursor libxfixes wayland mesa vulkan-icd-loader
```

If the runtime libraries are present but you cannot install `-dev` packages
(no root, locked-down machine, ...), the same headers can be set up per-user
without touching system files:

```sh
./scripts/setup-linux-deps.sh
```

It downloads the Debian/Ubuntu `-dev` packages with `apt-get download`,
extracts them under `~/.local/lib/simplenvim-deps`, and installs a small
`pkg-config` wrapper in `~/.local/bin` that points at that tree. That
directory must come before `/usr/bin` on `PATH`; re-run the script after a
distro upgrade to refresh the headers.

You do **not** need a display server to *build*; you only need one to *run*
the GUI (a normal desktop session, or Wayland/X11 over SSH forwarding, or a
virtual display like Xvfb for headless testing).

## macOS

Gio's macOS backend uses Cocoa/Metal, which ship with the OS — you just need
the command-line build tools:

```sh
xcode-select --install
```

Install Neovim via Homebrew: `brew install neovim`.

## Windows

Gio's Windows backend uses Direct3D 11 via `cgo`, so you need a `gcc`
toolchain on `PATH`. The most common way to get one:

- Install [MSYS2](https://www.msys2.org/), then from an MSYS2 shell:
  ```sh
  pacman -S mingw-w64-x86_64-gcc
  ```
  and add `C:\msys64\mingw64\bin` to your Windows `PATH`.
- Or install [TDM-GCC](https://jmeubank.github.io/tdm-gcc/).

Install Neovim via `scoop install neovim` or the
[official installer](https://github.com/neovim/neovim/releases).

Verify `gcc` is visible to Go: `go env CGO_ENABLED` should print `1`, and
`gcc --version` should succeed in the same shell you run `go build` from.

## Build and run

All the Go code (and `go.mod`/`go.sum`) lives under [`src/`](../src), which
is the Go module root — `cd` there first:

```sh
cd src
go build ./...                            # sanity check everything compiles
go build -o simplenvim ./cmd/simplenvim   # produce a binary named simplenvim
                                           # (simplenvim.exe on Windows)
./simplenvim path/to/file.txt             # or just `./simplenvim` to open an
                                           # empty buffer
```

```sh
go build ./...; go build -o simplenvim ./cmd/simplenvim  # one line
```
or skip the explicit build and just:

```sh
cd src
go run ./cmd/simplenvim path/to/file.txt
```

### macOS: run as an app bundle — `scripts/run-macos.sh`

On macOS, prefer:

```sh
./scripts/run-macos.sh path/to/file.txt
```

It builds the binary, wraps it in `build/SimpleNvimEditor.app` (generating
`AppIcon.icns` from `src/internal/app/icons/icon_bg_black.png`), ad-hoc code-signs the
bundle, launches it through LaunchServices, and then prints the bundle
identity the running process actually got.

To build and sign the app without launching it, use
`./scripts/run-macos.sh --build-only`. To package an existing executable,
pass its path after `--build-only`, for example
`./scripts/run-macos.sh --build-only src/simplenvim`.

`go build && ./simplenvim` still works and is fine for iterating on editor
logic. What it cannot do is **voice dictation** — and it fails silently, with
no error and no log line.

The reason is that macOS resolves several per-app services — Dictation
(`NSTextInputContext`), microphone/TCC permission, and the Dock icon —
through the app's LaunchServices *bundle identity*. That identity comes from
`Info.plist`, which only exists inside a `.app`. A bare Mach-O binary has
none, so it inherits whatever launched it (Terminal, your editor, ...):

| | `./simplenvim` | `scripts/run-macos.sh` |
|---|---|---|
| `CFBundleIdentifier` | `[ NULL ]` | `io.github.kgfly.simplenvimeditor` |
| `fileType` | `????` | `APPL` |
| Dock icon | embedded 64 px PNG | the app's own |
| Voice dictation | never starts | works |

Dictation has nothing to attach a session to, so pressing the dictation
shortcut does nothing at all. Everything else — typing, Nvim, rendering —
is unaffected, which is what makes this confusing to diagnose.

**The Dock tile's name is the quickest tell:** `SimpleNvimEditor` means a
real bundle identity; `simplenvim` means it has none, and dictation will not
work. To confirm from the shell:

```sh
lsappinfo info -only bundleid "$(lsappinfo find pid=$(pgrep -n simplenvim) | head -1)"
```

Note that running the executable *from inside* a built bundle also works,
since LaunchServices resolves identity from the enclosing `.app` — useful
when you want dictation and stdout at the same time:

```sh
./build/SimpleNvimEditor.app/Contents/MacOS/simplenvim
```

For shipping a `.dmg`, see [Releasing](#releasing-official-build);
`packaging/macos/make-dmg.sh` performs the same signing step.

### Windows and Linux: run without installing

```sh
./scripts/run-linux.sh path/to/file.txt          # Linux
```

```powershell
.\scripts\run-windows.ps1 path\to\file.txt        # Windows (PowerShell)
```

Both build `build/simplenvim[.exe]` and run it in place, with the colored
and numbered icons working:

- **Windows** sets the title-bar and taskbar icons from the embedded PNGs
  at runtime, so a plain `go build` binary shows them too. Only the `.exe`
  file's own icon in Explorer needs the `app_windows.syso` resource that CI
  embeds.
- **Linux** on Wayland takes the dock icon from an installed `.desktop`
  file matching the app ID, so an uninstalled build shows a generic one.
  The script therefore runs on Xwayland (with `WAYLAND_DISPLAY` set to
  empty) when `DISPLAY` is available, where the window's own icon is used.
  Set `SIMPLENVIM_WAYLAND=1` to stay on Wayland.

### Icons

`src/internal/app/icons/icon_bg_<color>.png` are the hand-made base icons;
`icon_bg_<color>_<n>.png` (n = 2 to 99) are drawn from them by
`src/internal/app/icongen` and committed. After changing the drawing, run
`go generate ./internal/app` from `src/`; `TestIconsUpToDate` fails until
the committed icons match.

For Linux packages, `packaging/linux/make-assets.sh` installs the default
`simplenvim` icon at 16 to 512 px for menus and software centers, and every
other icon at 64 px only (the size it's drawn at; docks scale it), together
with a hidden `.desktop` entry per icon.

### Command-line flags

| Flag | Description |
|---|---|
| `-nvim /path/to/nvim` | Overrides the `nvim` executable to launch (default: whatever the config file says, or plain `nvim` resolved via `PATH`). |
| `--maximized` | Starts the editor window maximized. |
| `--version`, `-v` | Prints the version and exits. |

Positional arguments open files as usual. To forward Nvim flags or commands,
put them after `--`; they are passed to Nvim unchanged and in order:

```sh
/Applications/SimpleNvimEditor.app/Contents/MacOS/simplenvim \
  --maximized -- -c term -c edit /Users/k0g0kfq/data1/.nnn/n.todo
```

All simplenvim flags must come before `--`. This boundary prevents Nvim flags
such as `-c` from being mistaken for application flags.

For the `config.toml` file format (font/Nvim-launch settings, default
values, and file locations per OS), see the
[Configuration section in the README](../README.md#configuration).

## Testing

Tests live under `src/test/`, split into three tiers: `unit`, `integration`,
and `e2e`. Run everything at once from `src/` with:

```sh
go test ./...
```

### Unit tests — `test/unit`

No external dependencies (no Nvim, no display). These test the protocol
state machine (`uistate`), key/mouse translation (`input`), config loading
(`config`), and the Gio grid painter (`render`) in isolation, using
hand-built redraw batches instead of a real Nvim connection.

```sh
go test ./test/unit/...
go test ./test/unit/... -race         # check for data races (State is shared
                                       # between the redraw-pump goroutine and
                                       # the Gio frame goroutine)
go test ./test/unit/... -v            # see each test name
```

These always run and must always pass — they're the fast inner loop.

### Integration tests — `test/integration`

Spawn a real, isolated `nvim -u NONE -n --embed` child process (via the same
`nvimproc.Process` the app itself uses) and drive it through the actual
msgpack-rpc pipeline: attach, send key input, resize, send mouse events, and
quit — then verify the results both through our own mirrored `uistate` grid
*and* by asking the real Nvim process directly (e.g. `getline()`,
`&columns`), so a bug in our own decoding can't hide behind itself.

```sh
go test ./test/integration/...
```

These **skip themselves** (not fail) if `nvim` isn't found on `PATH`, so the
suite stays green on a machine without Neovim installed. On a machine that
has it, they spawn real processes and take a few seconds.

### End-to-end tests — `test/e2e`

Build the actual `simplenvim` binary, launch it under a virtual X11 display
(Xvfb), and verify it for real: a window with the right title appears, it
spawns an actual Nvim child process, a screenshot of the window shows
genuinely rendered content (not a blank frame), and killing the app cleans
up its Nvim child rather than leaking it.

```sh
go test ./test/e2e/...
```

These require, all on `PATH`: `nvim`, `go`, and (Linux-only) `Xvfb`,
`xdotool`, and ImageMagick's `import`. They **skip themselves** on
non-Linux, or if any tool is missing — Xvfb is X11-specific, so this tier
intentionally doesn't try to run on macOS/Windows dev machines.

On Debian/Ubuntu, the extra e2e-only tools are:

```sh
sudo apt-get install -y xvfb xdotool imagemagick
```

(`Xvfb` is provided by the `xvfb` package; ImageMagick provides `import`.)

### Coverage

Because the test tiers live in their own `_test` packages under `test/...`
rather than next to the source, plain `-cover` only reports on those
(mostly-empty) test packages themselves. To see real coverage of the
`internal/...` packages the tests exercise, use `-coverpkg`:

```sh
go test ./test/unit/... -coverpkg=./internal/... -coverprofile=cover.out
go tool cover -func=cover.out
```

## CI/CD

Workflows live in [`.github/workflows/`](../.github/workflows). The design
rationale (and the not-yet-implemented publishing channels) is in
[`ci-cd-setup.md`](ci-cd-setup.md).

| Workflow | Trigger | What it does |
|---|---|---|
| `pr.yml` | pull request / push to `main` | Build, vet, gofmt, unit + integration (`-race`) on Linux/macOS/Windows, e2e on Linux, coverage gate |
| `build-matrix.yml` | called by others | Reusable: builds the binary natively on all 6 OS/arch combos, uploads archives |
| `package.yml` | called by `release.yml` | Reusable: `.deb`/`.rpm` (nfpm), Windows `.exe` (Inno Setup), macOS `.dmg` (hdiutil) |
| `nightly.yml` | 09:00 UTC daily, or manual | Builds **only if `main` moved**; publishes `nightly-YYYYMMDD` pre-release, keeps the newest 7 |
| `release.yml` | tag `v*.*.*`, or manual | Full build + package + GitHub Release + build-provenance attestations |

### Coverage gate

`pr.yml` fails if total line coverage over `internal/...` drops below
**80%** (`MIN_COVERAGE` in the workflow). Coverage comes from the unit +
integration tiers only — e2e drives a separately-compiled binary, so its
execution isn't visible to `-coverpkg` (see §6).

The target in `ci-cd-setup.md` is 80%; the gate is set at 75% because
that's just under the measured 77.8% at the time it was added. Raise it as
the suite improves — it's a one-line change.

The gate, the gofmt check, and the e2e tier all run on Linux only. That's
deliberate: formatting is platform-independent, and the integration tier
*skips itself* when `nvim` is absent, so gating on a runner with a flaky
`nvim` install would fail for reasons unrelated to the change under test.

### Reproducing CI locally

```sh
cd src
go build ./... && go vet ./... && gofmt -l .
go test ./test/unit/... ./test/integration/... -race \
  -coverpkg=./internal/... -coverprofile=cover.out
go tool cover -func=cover.out | tail -1     # the gated number
go test ./test/e2e/...
```

Validate workflow edits before pushing — this catches bad expressions and
shell bugs that plain YAML linting misses:

```sh
actionlint    # https://github.com/rhysd/actionlint
```

### Triggering a nightly build manually

Go to **Actions → Nightly → Run workflow** on GitHub, optionally check
**"Build even if there are no new commits since the last nightly"**, and
click **Run workflow**. 

Or use the CLI:

```sh
gh workflow run nightly.yml                  # normal run (skips if no new commits)
gh workflow run nightly.yml -f force=true    # build regardless
```

### Releasing (official build)

Pushing to `main` does **not** create a release automatically. An official
release can be triggered in 3 ways:

Go to **Actions → Release → Run workflow**, enter the version (e.g.
`v1.0.0`), and click **Run workflow**. 

Or use the CLI:

```sh
gh workflow run release.yml -f version=v1.0.0
```

Or push a server tag

```sh
git tag v1.0.0
git push origin v1.0.0
```

Either way, `release.yml`:

1. Validates the version matches `vX.Y.Z`.
2. Builds the binary natively on all 6 OS/arch combinations
   (Linux/macOS/Windows × amd64/arm64) via `build-matrix.yml`.
   The version is stamped into the binary (`simplenvim --version`).
3. Produces native installers via `package.yml`:
   `.deb` and `.rpm` (nfpm), Windows `.exe` (Inno Setup; `-q` / `/q`
   installs unattended, like `/VERYSILENT`), macOS `.dmg` (hdiutil).
4. Generates SHA-256 checksums and GitHub Artifact Attestations
   (supply-chain provenance).
5. Creates a GitHub Release with all assets attached.

Builds are **unsigned** (Phase 1): macOS needs `xattr -c`
or right-click → Open on first launch, Windows needs *More info* →
*Run anyway*. Signing/notarization is Phase 2 — see `ci-cd-setup.md` §8.

Publishing to winget, Homebrew, AUR, and apt/rpm repos is **not** wired
up, since each needs secrets and external accounts that don't exist yet.
`ci-cd-setup.md` §7 has the recipes for when that changes.

## Versioning Rule
For v"X.Y.Z":

Z: bug fix. And Z does not bump Y.

Y: normal feature update.

X: major feature update else it gets bumped every 10 Y.

## Troubleshooting

**`pkg-config ... was not found in the pkg-config search path`** (Linux) —
install the missing `-dev` package(s) named in the error; see §2 above for
the full list up front.

**Build succeeds but the window never opens / immediately exits** — make
sure you actually have a display to render to (`$DISPLAY` or
`$WAYLAND_DISPLAY` set on Linux). For headless testing, run under Xvfb:
`Xvfb :99 -screen 0 1024x768x24 & DISPLAY=:99 ./simplenvim`.

**Voice dictation does nothing** (macOS) — you are almost certainly running
a bare binary rather than an app bundle. Build with `./scripts/run-macos.sh`
instead of `go build && ./simplenvim`; see
[the section above](#macos-run-as-an-app-bundle--scriptsrun-macossh). The
Dock icon is the giveaway: a generic or terminal icon means the process has
no bundle identity, and Dictation has nothing to attach to.

**Nvim seems to open but nothing happens after that** — check that `nvim`
(or your configured `-nvim` path) actually starts standalone; a broken user
`init.lua`/`init.vim` that hangs on startup will hang `simplenvim` too, since
it's the same process.
