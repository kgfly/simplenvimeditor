//go:build linux

package editorapp

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func platformUpdateKind() (updateKind, error) {
	exe, err := os.Executable()
	if err != nil {
		return updateKind{}, err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	arch := runtime.GOARCH
	switch detectLinuxPackageKind(exe) {
	case "deb":
		return updateKind{Name: "deb", Suffix: "_linux_" + arch + ".deb"}, nil
	case "rpm":
		return updateKind{Name: "rpm", Suffix: "_linux_" + arch + ".rpm"}, nil
	case "arch":
		return updateKind{Name: "arch", Suffix: "_linux_" + arch + ".pkg.tar.zst"}, nil
	default:
		return updateKind{Name: "tar", Suffix: "_linux_" + arch + ".tar.gz"}, nil
	}
}

func detectLinuxPackageKind(exe string) string {
	if out, err := exec.Command("dpkg-query", "-S", exe).Output(); err == nil && strings.Contains(string(out), "simplenvim") {
		return "deb"
	}
	if out, err := exec.Command("rpm", "-qf", exe).Output(); err == nil && strings.Contains(string(out), "simplenvim") {
		return "rpm"
	}
	if out, err := exec.Command("pacman", "-Qo", exe).Output(); err == nil && strings.Contains(string(out), "simplenvim") {
		return "arch"
	}
	return "tar"
}

func installUpdate(_ *App, kind updateKind, assetPath, _ string, tempDir string) error {
	switch kind.Name {
	case "deb":
		return runPrivileged("dpkg", "--force-downgrade", "-i", assetPath)
	case "rpm":
		return runPrivileged("rpm", "-U", "--oldpackage", "--replacepkgs", "--replacefiles", assetPath)
	case "arch":
		return runPrivileged("pacman", "-U", "--noconfirm", assetPath)
	default:
		return installLinuxTarball(assetPath, tempDir)
	}
}

func runPrivileged(name string, args ...string) error {
	cmdPath := ""
	if p, err := exec.LookPath(name); err == nil {
		cmdPath = p
	} else {
		return fmt.Errorf("%s is not installed", name)
	}
	if pkexec, err := exec.LookPath("pkexec"); err == nil {
		cmd := exec.Command(pkexec, append([]string{cmdPath}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if sudo, err := exec.LookPath("sudo"); err == nil {
		cmd := exec.Command(sudo, append([]string{"-n", cmdPath}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return fmt.Errorf("installing the package needs pkexec or passwordless sudo")
}

func installLinuxTarball(assetPath, tempDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return installLinuxTarballTo(assetPath, tempDir, exe)
}

func installLinuxTarballTo(assetPath, tempDir, exe string) error {
	extracted := filepath.Join(tempDir, "simplenvim.new")
	if err := extractTarballBinary(assetPath, extracted); err != nil {
		return err
	}
	// Write next to the installed binary and rename, so running instances
	// keep their old inode while new launches see the update.
	stage := filepath.Join(filepath.Dir(exe), ".simplenvim-update-"+randomID())
	if err := copyFile(extracted, stage, 0755); err == nil {
		if err := os.Rename(stage, exe); err == nil {
			return nil
		}
		_ = os.Remove(stage)
	}
	return runPrivileged("install", "-m", "0755", extracted, exe)
}

func extractTarballBinary(assetPath, dst string) error {
	f, err := os.Open(assetPath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == "simplenvim" {
			return writeReaderFile(tr, dst, 0755)
		}
	}
	return fmt.Errorf("archive has no simplenvim binary")
}

func writeReaderFile(r io.Reader, dst string, mode os.FileMode) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
