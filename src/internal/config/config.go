// Package config loads user-facing settings for SimpleNvimEditor from a TOML
// file, applying sane cross-platform defaults when no file (or no value) is
// present. Nvim itself remains the source of truth for editing behavior;
// everything here only configures the GUI shell.
package config

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/BurntSushi/toml"

	"github.com/kgfly/SimpleNvimEditor/internal/input"
)

// Config holds all GUI-level settings.
type Config struct {
	Editor EditorConfig `toml:"editor"`
	Nvim   NvimConfig   `toml:"nvim"`
}

// EditorConfig controls font and rendering behavior.
type EditorConfig struct {
	// FontSize is the monospace grid font size, in points.
	FontSize float64 `toml:"font_size"`
	// UseSystemFonts is set automatically when FontFamily differs from
	// the bundled default; users never need to set it.
	UseSystemFonts bool
	// FontFamily selects the monospace font. When set to something other
	// than the default "monospace", system font resolution is used
	// instead of the bundled Go Mono typeface.
	FontFamily string `toml:"font_family"`
	// AltIsMeta sends Alt/Option chords to Nvim as <A-...> mappings.
	//
	// A pointer so that "absent" is distinguishable from "explicitly
	// false": the default is true, which a plain bool could not express
	// through TOML's zero value. See input.Policy for what it controls
	// and why macOS is the only platform where turning it off is
	// meaningful (it costs you Option-composed characters like "å").
	AltIsMeta *bool `toml:"alt_is_meta"`
	// TitlePrefix prepends the icon color code and instance number, e.g.
	// "re1 ", to the window title of editors started with a
	// SIMPLENVIM_BG_<COLOR> variable.
	TitlePrefix bool `toml:"title_prefix"`
	// Scrollbar draws a scrollbar on the right edge of every window whose
	// content overflows it, terminals included. Click the track to jump,
	// drag the thumb to scroll. Off by default.
	Scrollbar bool `toml:"scrollbar"`
	// ScrollbarWidth is the bar's width in points, capped at one cell.
	// Zero (the default) means two thirds of a cell.
	ScrollbarWidth float64 `toml:"scrollbar_width"`
	// AttentionOnBell asks the OS for the user's attention when Nvim rings
	// the bell (a terminal job printing "\a", for one) while the window is
	// not focused: the Dock icon bounces and gets a badge on macOS, the
	// taskbar button flashes on Windows, and the window is marked urgent
	// on Linux. Off by default.
	AttentionOnBell bool `toml:"attention_on_bell"`
	// AlwaysNotify lets Nvim request attention explicitly, even while the
	// window is focused. Off by default.
	AlwaysNotify bool `toml:"always_notify"`
}

// NvimConfig controls how the backend Nvim process is located and launched.
type NvimConfig struct {
	// Command is the nvim executable to run. Defaults to "nvim", resolved
	// via PATH, which works the same way on Linux, macOS, and Windows.
	Command string `toml:"command"`
	// ExtraArgs are appended verbatim to the nvim invocation.
	ExtraArgs []string `toml:"extra_args"`
}

// Default returns the built-in configuration used when no config file is
// present, or to fill in zero-valued fields from a partially specified file.
func Default() Config {
	return Config{
		Editor: EditorConfig{
			FontSize:       14,
			UseSystemFonts: false,
			FontFamily:     "monospace",
		},
		Nvim: NvimConfig{
			Command:   "nvim",
			ExtraArgs: nil,
		},
	}
}

// Load reads the config file from the platform-appropriate config directory
// (see Dir), overlaying it on top of Default. A missing file is not an
// error; it just means "use the defaults".
func Load() (Config, error) {
	cfg := Default()

	path, err := FilePath()
	if err != nil {
		// Not being able to determine a config dir is not fatal: fall
		// back to defaults rather than refusing to start the editor.
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}

	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return cfg, err
	}
	if cfg.Editor.FontSize <= 0 {
		cfg.Editor.FontSize = Default().Editor.FontSize
	}
	if cfg.Nvim.Command == "" {
		cfg.Nvim.Command = Default().Nvim.Command
	}
	if cfg.Editor.FontFamily != "" && cfg.Editor.FontFamily != Default().Editor.FontFamily {
		cfg.Editor.UseSystemFonts = true
	}
	return cfg, nil
}

// InputPolicy returns the key-handling policy implied by the config.
func (c EditorConfig) InputPolicy() input.Policy {
	p := input.DefaultPolicy()
	if c.AltIsMeta != nil {
		p.AltIsMeta = *c.AltIsMeta
	}
	return p
}

// Dir returns the directory SimpleNvimEditor keeps its config file in,
// following each OS's usual convention via os.UserConfigDir.
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "simplenvimeditor"), nil
}

// FilePath returns the full path to the config.toml file.
func FilePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// ScriptFallbacks returns families that, between them, cover the scripts a
// typical programming font omits: CJK, kana, hangul and friends.
//
// No single monospace font covers Unicode, and the gap is not neatly
// "CJK": Hack Nerd Font Mono, for instance, has the shared Han characters
// but not the simplified-only ones, so a line of Chinese comes out half
// text and half tofu. Listing per-script families after the user's choice
// lets the shaper resolve each character in the first family that has it.
//
// The list must also survive a *weighted* request. A font_family of
// "... Bold" applies Bold to every family in the chain, and most macOS CJK
// faces (PingFang, Hiragino, even Menlo) ship no bold CJK: at Bold they
// report the character as missing and it renders as tofu. Heiti SC and
// Songti SC do have bold coverage, so they are included as the weighted
// backstop -- without them "你好" loses 你 the moment the font is bold.
//
// Deliberately excluded: Arial Unicode MS. It matches almost any character
// and so wins the fallback race from proper CJK faces, but it is
// proportional rather than monospace, which is what made "你知道吗" render
// with characters of visibly different sizes on one line.
//
// The OS color-emoji face comes last so it only resolves what no text face
// covers (e.g. 😀 🚀 ✅), rather than replacing text-style symbols like ⚠.
func ScriptFallbacks() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{
			"Menlo",
			"PingFang SC",
			"PingFang TC",
			"Heiti SC",
			"Songti SC",
			"Hiragino Sans",
			"Apple SD Gothic Neo",
			"Apple Color Emoji",
		}
	case "windows":
		return []string{
			"Consolas",
			"Microsoft YaHei",
			"Microsoft JhengHei",
			"Yu Gothic",
			"Malgun Gothic",
			"Segoe UI Emoji",
		}
	default:
		return []string{
			"DejaVu Sans Mono",
			"Noto Sans Mono CJK SC",
			"Noto Sans CJK SC",
			"Noto Sans CJK JP",
			"Noto Sans CJK KR",
			"Noto Color Emoji",
		}
	}
}

// DefaultFontFamilyForOS returns a reasonable monospace font family for
// the current OS, as a starting point for users who want to set font_family.
func DefaultFontFamilyForOS() string {
	switch runtime.GOOS {
	case "windows":
		return "Consolas"
	case "darwin":
		return "Menlo"
	default:
		return "monospace"
	}
}
