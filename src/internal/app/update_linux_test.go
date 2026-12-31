//go:build linux

package editorapp

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func tarGzForTest(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{Name: name, Mode: 0755, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLinuxDetectPackageKind(t *testing.T) {
	for _, tt := range []struct {
		name string
		fake string
		want string
	}{
		{"deb", "dpkg-query", "deb"},
		{"rpm", "rpm", "rpm"},
		{"arch", "pacman", "arch"},
		{"tar", "", "tar"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.fake != "" {
				body := "#!/bin/sh\necho 'simplenvim: /usr/bin/simplenvim'\n"
				writeTestScript(t, dir, tt.fake, body)
			}
			if tt.fake == "pacman" {
				writeTestScript(t, dir, "pacman", "#!/bin/sh\necho '/usr/bin/simplenvim is owned by simplenvim 1.0'\n")
			}
			t.Setenv("PATH", dir)
			if got := detectLinuxPackageKind("/usr/bin/simplenvim"); got != tt.want {
				t.Fatalf("detect = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLinuxPlatformUpdateKind(t *testing.T) {
	for _, tt := range []struct {
		fake string
		name string
	}{
		{"dpkg-query", "deb"},
		{"rpm", "rpm"},
		{"pacman", "arch"},
		{"", "tar"},
	} {
		dir := t.TempDir()
		if tt.fake != "" {
			writeTestScript(t, dir, tt.fake, "#!/bin/sh\necho 'simplenvim: /usr/bin/simplenvim'\n")
		}
		t.Setenv("PATH", dir)
		kind, err := platformUpdateKind()
		if err != nil || kind.Name != tt.name {
			t.Fatalf("platformUpdateKind = %+v, %v; want %q", kind, err, tt.name)
		}
		wantSuffix := map[string]string{
			"deb":  "_linux_" + runtime.GOARCH + ".deb",
			"rpm":  "_linux_" + runtime.GOARCH + ".rpm",
			"arch": "_linux_" + runtime.GOARCH + ".pkg.tar.zst",
			"tar":  "_linux_" + runtime.GOARCH + ".tar.gz",
		}[tt.name]
		if kind.Suffix != wantSuffix {
			t.Fatalf("suffix = %q, want %q", kind.Suffix, wantSuffix)
		}
	}
}

func TestLinuxInstallUpdateDispatch(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "pkexec.log")
	writeTestScript(t, dir, "pkexec", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$PKEXEC_LOG\"\nexit \"${PKEXEC_EXIT:-0}\"\n")
	for _, name := range []string{"dpkg", "rpm", "pacman"} {
		writeTestScript(t, dir, name, "#!/bin/sh\nexit 0\n")
	}
	t.Setenv("PATH", dir)
	t.Setenv("PKEXEC_LOG", log)

	for _, name := range []string{"deb", "rpm", "arch"} {
		if err := installUpdate(&App{}, updateKind{Name: name}, "/tmp/pkg", "v1", dir); err != nil {
			t.Fatalf("installUpdate(%s): %v", name, err)
		}
		data, _ := os.ReadFile(log)
		if !strings.Contains(string(data), "/tmp/pkg") {
			t.Fatalf("%s args = %q", name, data)
		}
	}

	t.Setenv("PKEXEC_EXIT", "1")
	if err := installUpdate(&App{}, updateKind{Name: "deb"}, "/tmp/pkg", "v1", dir); err == nil {
		t.Fatal("failed pkexec accepted")
	}
}

func TestLinuxRunPrivilegedFallbacks(t *testing.T) {
	dir := t.TempDir()
	writeTestScript(t, dir, "dpkg", "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", dir)
	if err := runPrivileged("dpkg", "-i", "/tmp/x"); err == nil {
		t.Fatal("expected missing pkexec/sudo error")
	}

	writeTestScript(t, dir, "pkexec", "#!/bin/sh\nexit 1\n")
	if err := runPrivileged("dpkg", "-i", "/tmp/x"); err == nil {
		t.Fatal("expected pkexec failure")
	}
	os.Remove(filepath.Join(dir, "pkexec"))

	log := filepath.Join(dir, "sudo.log")
	writeTestScript(t, dir, "sudo", "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$SUDO_LOG\"\nexit 0\n")
	t.Setenv("SUDO_LOG", log)
	if err := runPrivileged("dpkg", "-i", "/tmp/x"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(log)
	if !strings.Contains(string(data), "-n") {
		t.Fatalf("sudo args = %q", data)
	}
}

func TestLinuxExtractAndInstallTarball(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.tar.gz")
	if err := os.WriteFile(good, tarGzForTest(t, map[string]string{"simplenvim/simplenvim": "new-binary"}), 0600); err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(dir, "extracted")
	if err := extractTarballBinary(good, extracted); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(extracted); string(data) != "new-binary" {
		t.Fatalf("extracted = %q", data)
	}

	empty := filepath.Join(dir, "empty.tar.gz")
	if err := os.WriteFile(empty, tarGzForTest(t, map[string]string{"other": "x"}), 0600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarballBinary(empty, filepath.Join(dir, "out")); err == nil {
		t.Fatal("archive without binary accepted")
	}
	bad := filepath.Join(dir, "bad.tar.gz")
	if err := os.WriteFile(bad, []byte("not gzip"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarballBinary(bad, filepath.Join(dir, "out2")); err == nil {
		t.Fatal("bad archive accepted")
	}
	if err := extractTarballBinary(filepath.Join(dir, "missing"), filepath.Join(dir, "out3")); err == nil {
		t.Fatal("missing archive accepted")
	}
	if err := writeReaderFile(strings.NewReader("x"), filepath.Join(dir, "missing", "f"), 0644); err == nil {
		t.Fatal("write to missing dir accepted")
	}
	if err := installLinuxTarballTo(filepath.Join(dir, "missing"), dir, filepath.Join(dir, "target")); err == nil {
		t.Fatal("missing tarball install accepted")
	}
	if err := installLinuxTarball(filepath.Join(dir, "missing"), dir); err == nil {
		t.Fatal("missing tarball accepted")
	}

	target := filepath.Join(dir, "simplenvim")
	if err := os.WriteFile(target, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := installLinuxTarballTo(good, work, target); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); string(data) != "new-binary" {
		t.Fatalf("target = %q", data)
	}
}
