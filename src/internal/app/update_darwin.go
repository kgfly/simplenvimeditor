//go:build darwin

package editorapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func platformUpdateKind() (updateKind, error) {
	if _, err := darwinAppBundle(); err != nil {
		return updateKind{}, err
	}
	return updateKind{Name: "dmg", Suffix: "_darwin_" + runtime.GOARCH + ".dmg"}, nil
}

func darwinAppBundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	for {
		if strings.HasSuffix(dir, ".app") {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("not running from a SimpleNvimEditor.app bundle")
}

func installUpdate(_ *App, _ updateKind, assetPath, _ string, tempDir string) error {
	target, err := darwinAppBundle()
	if err != nil {
		return err
	}
	mountDir := filepath.Join(tempDir, "mnt")
	if err := os.MkdirAll(mountDir, 0700); err != nil {
		return err
	}
	if out, err := exec.Command("hdiutil", "attach", "-nobrowse", "-readonly", "-mountpoint", mountDir, assetPath).CombinedOutput(); err != nil {
		return fmt.Errorf("mount dmg: %w: %s", err, strings.TrimSpace(string(out)))
	}
	defer exec.Command("hdiutil", "detach", mountDir, "-quiet").Run()

	entries, err := os.ReadDir(mountDir)
	if err != nil {
		return err
	}
	var srcApp string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasSuffix(entry.Name(), ".app") {
			srcApp = filepath.Join(mountDir, entry.Name())
			break
		}
	}
	if srcApp == "" {
		return fmt.Errorf("dmg contains no .app bundle")
	}

	staging := filepath.Join(filepath.Dir(target), ".SimpleNvimEditor.update-"+randomID()+".app")
	if out, err := exec.Command("ditto", srcApp, staging).CombinedOutput(); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("copy app bundle: %w: %s", err, strings.TrimSpace(string(out)))
	}
	_ = exec.Command("xattr", "-cr", staging).Run()

	backup := filepath.Join(filepath.Dir(target), ".SimpleNvimEditor.old-"+randomID()+".app")
	if err := os.Rename(target, backup); err != nil {
		_ = os.RemoveAll(staging)
		return fmt.Errorf("replace app bundle: %w", err)
	}
	if err := os.Rename(staging, target); err != nil {
		_ = os.Rename(backup, target)
		_ = os.RemoveAll(staging)
		return fmt.Errorf("replace app bundle: %w", err)
	}
	_ = os.RemoveAll(backup)
	return nil
}
