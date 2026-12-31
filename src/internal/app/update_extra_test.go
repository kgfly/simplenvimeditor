package editorapp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kgfly/SimpleNvimEditor/internal/nvimproc"
)

func TestLuaQuote(t *testing.T) {
	got := luaQuote("a\"b\\c\n\r\t\x01\x7f")
	want := `"a\"b\\c\n\r\t\001\127"`
	if got != want {
		t.Fatalf("luaQuote = %q, want %q", got, want)
	}
}

func TestProcAccessorsAndNotifyLua(t *testing.T) {
	a := &App{}
	if a.getProc() != nil {
		t.Fatal("expected nil proc")
	}
	a.setProc(nil)
	if a.getProc() != nil {
		t.Fatal("expected nil proc after set")
	}
	a.notifyLua("hello", false)
	a.notifyLua("boom", true)
}

func TestNotifyLuaWithNvim(t *testing.T) {
	path, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not found")
	}
	proc, err := nvimproc.Spawn(path, []string{"-u", "NONE", "-n"}, nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = proc.Nvim.Close()
		<-proc.Exited
	})
	a := &App{}
	a.setProc(proc)
	a.notifyLua("hello from update", false)
	a.notifyLua("bad update", true)
	deadline := time.Now().Add(3 * time.Second)
	for {
		var out string
		_ = proc.Nvim.Eval("execute('messages')", &out)
		if strings.Contains(out, "hello from update") && strings.Contains(out, "bad update") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("messages = %q", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	if err := copyFile(src, dst, 0600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "data" {
		t.Fatalf("copied %q", got)
	}
	if err := copyFile(filepath.Join(dir, "missing"), dst, 0600); err == nil {
		t.Fatal("copied a missing file")
	}
	if err := copyFile(src, filepath.Join(dir, "missing", "dst"), 0600); err == nil {
		t.Fatal("copied to a missing directory")
	}
}

func TestDownloadFileErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.WriteHeader(http.StatusBadGateway)
		case "/big":
			_, _ = w.Write([]byte("1234567890"))
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()

	if err := downloadFile("://bad", filepath.Join(t.TempDir(), "f"), "dev", 0); err == nil {
		t.Fatal("accepted invalid URL")
	}
	if err := downloadFile(srv.URL+"/status", filepath.Join(t.TempDir(), "f"), "dev", 0); err == nil {
		t.Fatal("accepted HTTP error")
	}
	if err := downloadFile(srv.URL+"/ok", t.TempDir(), "dev", 0); err == nil {
		t.Fatal("created a directory as a file")
	}
	if err := downloadFile(srv.URL+"/big", filepath.Join(t.TempDir(), "f"), "dev", 3); err == nil {
		t.Fatal("accepted an oversized file")
	}
}

func TestChecksumAndHashErrors(t *testing.T) {
	dir := t.TempDir()
	if _, err := checksumFor(filepath.Join(dir, "missing"), "x"); err == nil {
		t.Fatal("missing sums file accepted")
	}
	sums := filepath.Join(dir, "sums")
	if err := os.WriteFile(sums, []byte("abc  other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := checksumFor(sums, "x"); err == nil {
		t.Fatal("missing checksum accepted")
	}
	if _, err := fileSHA256(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("hashed a missing file")
	}
}

func TestDownloadUpdateAssetErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sums":
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  other\n"))
		default:
			_, _ = w.Write([]byte("payload"))
		}
	}))
	defer srv.Close()

	rel := githubRelease{TagName: "v1", Assets: []releaseAsset{
		{Name: "pkg", BrowserDownloadURL: srv.URL + "/pkg"},
	}}
	if _, err := downloadUpdateAsset(rel, rel.Assets[0], t.TempDir(), "dev"); err == nil {
		t.Fatal("missing SHA256SUMS accepted")
	}
	rel.Assets = append(rel.Assets, releaseAsset{Name: updateSumsAsset, BrowserDownloadURL: srv.URL + "/missing"})
	if _, err := downloadUpdateAsset(rel, rel.Assets[0], t.TempDir(), "dev"); err == nil {
		t.Fatal("bad sums download accepted")
	}
	rel.Assets[1].BrowserDownloadURL = srv.URL + "/sums"
	if _, err := downloadUpdateAsset(rel, rel.Assets[0], t.TempDir(), "dev"); err == nil {
		t.Fatal("missing checksum entry accepted")
	}
	if _, err := downloadUpdateAsset(rel, rel.Assets[0], t.TempDir(), "dev"); err == nil {
		t.Fatal("non-matching checksum accepted")
	}
}

func TestPlatformUpdateKindFailureHook(t *testing.T) {
	// Covered in platform-specific tests; this checks the hook path.
	a := &App{updateKindFn: func() (updateKind, error) { return updateKind{}, errors.New("no kind") }}
	_, err := a.currentUpdateKind()
	if err == nil {
		t.Fatal("expected hook error")
	}
}

func writeUpdateReleaseServer(t *testing.T) (*httptest.Server, []byte) {
	t.Helper()
	payload := []byte("fake asset payload")
	sum := sha256.Sum256(payload)
	sums := hex.EncodeToString(sum[:]) + "  pkg.bin\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v2.0.0",
				Assets: []releaseAsset{
					{Name: updateSumsAsset, BrowserDownloadURL: "http://" + r.Host + "/sums"},
					{Name: "pkg.bin", BrowserDownloadURL: "http://" + r.Host + "/pkg"},
				},
			})
		case "/releases":
			_, _ = w.Write([]byte(`[{"tag_name":"nightly-20261230","assets":[
				{"name":"SHA256SUMS.txt","browser_download_url":"http://` + r.Host + `/sums"},
				{"name":"pkg.bin","browser_download_url":"http://` + r.Host + `/pkg"}]}]`))
		case "/sums":
			_, _ = w.Write([]byte(sums))
		default:
			_, _ = w.Write(payload)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, payload
}

func TestRunUpdatePaths(t *testing.T) {
	srv, payload := writeUpdateReleaseServer(t)
	kind := updateKind{Name: "test", Suffix: "pkg.bin"}

	run := func(a *App, mode string) {
		t.Helper()
		a.runUpdate(mode)
	}

	// Fetch failure.
	a := &App{options: Options{Version: "1.0.0"}, versionCheckURL: "://bad"}
	run(a, "stable")

	// Missing tag.
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"  "}`))
	}))
	defer empty.Close()
	a = &App{options: Options{Version: "1.0.0"}, versionCheckURL: empty.URL}
	run(a, "stable")

	// Platform kind failure.
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/releases/latest",
		updateKindFn:    func() (updateKind, error) { return updateKind{}, errors.New("no kind") },
	}
	run(a, "stable")

	// Missing asset.
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/releases/latest",
		updateKindFn:    func() (updateKind, error) { return updateKind{Suffix: "_missing"}, nil },
	}
	run(a, "stable")

	// Download failure: use a kind whose suffix matches but server gives 404 for asset.
	badAsset := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v2.0.0",
				Assets: []releaseAsset{
					{Name: updateSumsAsset, BrowserDownloadURL: "http://" + r.Host + "/sums"},
					{Name: "pkg.bin", BrowserDownloadURL: "http://" + r.Host + "/missing"},
				},
			})
		default:
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  pkg.bin\n"))
		}
	}))
	defer badAsset.Close()
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: badAsset.URL + "/releases/latest",
		updateKindFn:    func() (updateKind, error) { return kind, nil },
	}
	run(a, "stable")

	// Install failure has its own temp cleanup.
	var called bool
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/releases/latest",
		updateKindFn:    func() (updateKind, error) { return kind, nil },
		updateInstallFn: func(a *App, k updateKind, path, version, tempDir string) error {
			called = true
			data, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(data, payload) {
				t.Fatalf("installed asset = %q, %v", data, err)
			}
			return errors.New("install failed")
		},
	}
	run(a, "stable")
	if !called {
		t.Fatal("install hook was not called")
	}

	// Handed off path.
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/releases/latest",
		updateKindFn:    func() (updateKind, error) { return kind, nil },
		updateInstallFn: func(*App, updateKind, string, string, string) error { return errUpdateHandedOff },
	}
	run(a, "stable")

	// Success path, including nightly mode.
	var tempDir string
	a = &App{
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/releases/latest",
		nightlyCheckURL: srv.URL + "/releases",
		updateKindFn:    func() (updateKind, error) { return kind, nil },
		updateInstallFn: func(a *App, k updateKind, path, version, dir string) error {
			tempDir = dir
			if version != "nightly-20261230" {
				t.Fatalf("version = %q", version)
			}
			return nil
		},
	}
	run(a, "nightly")
	if tempDir == "" {
		t.Fatal("install hook not called")
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir not cleaned: %v", err)
	}
}

func TestRunUpdateHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX shell scripts")
	}
	if err := RunUpdateHelper(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing config accepted")
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunUpdateHelper(bad); err == nil {
		t.Fatal("bad JSON accepted")
	}

	// Cancel path.
	tempDir := filepath.Join(t.TempDir(), "temp")
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		t.Fatal(err)
	}
	cancel := filepath.Join(tempDir, "cancel")
	if err := os.WriteFile(cancel, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "cfg.json")
	cfg := updateHelperConfig{HostPID: os.Getpid(), CancelFile: cancel, TempDir: tempDir}
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunUpdateHelper(cfgPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("cancel path did not remove temp: %v", err)
	}

	// Installer success + relaunch.
	work := t.TempDir()
	tempDir = filepath.Join(work, "temp")
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		t.Fatal(err)
	}
	setupLog := filepath.Join(work, "setup.log")
	setup := writeTestScript(t, work, "setup.sh", "#!/bin/sh\nprintf '%s\\n' \"$@\" > "+setupLog+"\n")
	relaunchLog := filepath.Join(work, "relaunch.log")
	relaunch := writeTestScript(t, work, "relaunch.sh", "#!/bin/sh\nprintf '%s\\n' \"$@\" > "+relaunchLog+"\n")
	cfg = updateHelperConfig{
		HostPID:    99999999,
		CancelFile: filepath.Join(tempDir, "cancel"),
		SetupPath:  setup,
		ExePath:    relaunch,
		Args:       []string{"one", "two"},
		WorkDir:    work,
		TempDir:    tempDir,
	}
	data, _ = json.Marshal(cfg)
	cfgPath = filepath.Join(work, "helper.json")
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunUpdateHelper(cfgPath); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(setupLog); !strings.Contains(string(got), "/VERYSILENT") {
		t.Fatalf("installer args = %q", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got, err := os.ReadFile(relaunchLog); err == nil && strings.Contains(string(got), "one") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("relaunch was not started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir not cleaned: %v", err)
	}

	// Installer failure.
	tempDir = filepath.Join(work, "fail-temp")
	if err := os.MkdirAll(tempDir, 0700); err != nil {
		t.Fatal(err)
	}
	failSetup := writeTestScript(t, work, "fail-setup.sh", "#!/bin/sh\nexit 1\n")
	cfg = updateHelperConfig{
		HostPID:    99999999,
		CancelFile: filepath.Join(tempDir, "cancel"),
		SetupPath:  failSetup,
		TempDir:    tempDir,
	}
	data, _ = json.Marshal(cfg)
	cfgPath = filepath.Join(work, "fail-helper.json")
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunUpdateHelper(cfgPath); err == nil {
		t.Fatal("failed installer accepted")
	}
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir not cleaned on failure: %v", err)
	}
}

func writeTestScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	return path
}
