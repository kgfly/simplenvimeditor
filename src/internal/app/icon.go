package editorapp

import (
	"bytes"
	"embed"
	"image"
	"image/draw"
	_ "image/png"
	"runtime"
	"strings"

	gioapp "gioui.org/app"
)

//go:generate go run ./icongen icons
//go:embed icons/icon_bg_*.png
var iconFiles embed.FS

// iconColors are the available icon backgrounds, in the order the
// SIMPLENVIM_BG_<COLOR> variables are checked.
var iconColors = []string{"blue", "green", "yellow", "red", "orange", "purple", "pink", "brown", "black", "white", "gray"}

const (
	defaultIconColor = "black"
	iconEnvPrefix    = "SIMPLENVIM_BG_"
)

// iconPNG returns the embedded icon for icon (a color, optionally with an
// _<n> instance number), falling back to the default.
func iconPNG(icon string) []byte {
	data, err := iconFiles.ReadFile("icons/icon_bg_" + icon + ".png")
	if err != nil {
		data, _ = iconFiles.ReadFile("icons/icon_bg_" + defaultIconColor + ".png")
	}
	return data
}

// startupIcon picks the icon color from a SIMPLENVIM_BG_<COLOR> variable,
// else the default, and reports whether to number it: only a color chosen
// by a variable is numbered, SIMPLENVIM_BG_DEFAULT choosing the default.
func startupIcon(environ []string) (color string, numbered bool) {
	if c := envIconColor(environ); c != "" {
		return c, true
	}
	return defaultIconColor, false
}

// envIconColor returns the color of the first SIMPLENVIM_BG_<COLOR>
// variable set in environ (names compared case-insensitively), the default
// color for SIMPLENVIM_BG_DEFAULT, or "".
func envIconColor(environ []string) string {
	set := map[string]bool{}
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if len(name) > len(iconEnvPrefix) && strings.EqualFold(name[:len(iconEnvPrefix)], iconEnvPrefix) {
			set[strings.ToLower(name[len(iconEnvPrefix):])] = true
		}
	}
	for _, c := range iconColors {
		if set[c] {
			return c
		}
	}
	if set["default"] {
		return defaultIconColor
	}
	return ""
}

// appID is the X11 WM_CLASS / Wayland app_id that desktops match to a
// .desktop file (and so to its icon) for icon, e.g. simplenvim-green-2.
func appID(icon string) string {
	if icon == defaultIconColor {
		return "simplenvim"
	}
	return "simplenvim-" + strings.ReplaceAll(icon, "_", "-")
}

// setAppIdentity gives a non-default icon its own desktop identity so
// taskbars show and group it separately. It must run before any window
// exists: none of these identities can be changed on an existing window.
func setAppIdentity(color string) {
	if color == defaultIconColor {
		return
	}
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd":
		gioapp.ID = appID(color)
	case "windows":
		setProcessAppID(color)
	}
}

// retagWindow gives the window the desktop identity of icon after
// :SnvimSlot renumbered it; setWindowIcon has already changed the icon
// itself.
func retagWindow(win *gioapp.Window, view any, icon string) {
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd":
		// For a window reopened after a cancelled close; Wayland cannot
		// change the app ID of an existing one.
		gioapp.ID = appID(icon)
	case "windows":
		// Both have to happen on the window thread; see installClassIcon.
		win.Run(func() {
			installClassIcon(view, icon)
			setWindowAppID(view, icon)
		})
	}
}

func decodeIcon(data []byte) *image.NRGBA {
	src, _, _ := image.Decode(bytes.NewReader(data))
	img, ok := src.(*image.NRGBA)
	if ok {
		return img
	}
	b := src.Bounds()
	img = image.NewNRGBA(b)
	draw.Draw(img, b, src, b.Min, draw.Src)
	return img
}
