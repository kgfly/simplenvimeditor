package editorapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kgfly/SimpleNvimEditor/internal/nvimproc"
)

func TestSameVersion(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"1.2.3", "v1.2.3", true},
		{"v1.2.3", "1.2.3", true},
		{"1.2.3", "1.2.4", false},
		{"dev", "v1.2.3", false},
	} {
		if got := sameVersion(tt.a, tt.b); got != tt.want {
			t.Errorf("sameVersion(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestReleaseAssetFor(t *testing.T) {
	rel := githubRelease{
		TagName: "v1.2.3",
		Assets: []releaseAsset{
			{Name: "SHA256SUMS.txt"},
			{Name: "simplenvim_1.2.3_linux_amd64.deb"},
			{Name: "simplenvim_1.2.3_windows_amd64-setup.exe"},
		},
	}
	got, err := releaseAssetFor(rel, updateKind{Suffix: "_windows_amd64-setup.exe"})
	if err != nil || got.Name != "simplenvim_1.2.3_windows_amd64-setup.exe" {
		t.Fatalf("asset = %+v, %v", got, err)
	}
	if _, err := releaseAssetFor(rel, updateKind{Suffix: "_darwin_arm64.dmg"}); err == nil {
		t.Fatal("found a missing asset")
	}
}

func TestDownloadUpdateAsset(t *testing.T) {
	payload := []byte("fake package data")
	sum := sha256.Sum256(payload)
	sums := hex.EncodeToString(sum[:]) + "  simplenvim_1.2.3_linux_amd64.deb\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SHA256SUMS.txt":
			_, _ = w.Write([]byte(sums))
		case "/simplenvim_1.2.3_linux_amd64.deb":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rel := githubRelease{TagName: "v1.2.3", Assets: []releaseAsset{
		{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/SHA256SUMS.txt"},
		{Name: "simplenvim_1.2.3_linux_amd64.deb", BrowserDownloadURL: srv.URL + "/simplenvim_1.2.3_linux_amd64.deb"},
	}}
	tempDir := t.TempDir()
	got, err := downloadUpdateAsset(rel, rel.Assets[1], tempDir, "1.2.2")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(got)
	if err != nil || string(data) != string(payload) {
		t.Fatalf("downloaded %q, %v", data, err)
	}

	// A checksum mismatch must be rejected and leave no usable asset.
	rel.Assets[0].BrowserDownloadURL = srv.URL + "/SHA256SUMS.txt"
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHA256SUMS.txt") {
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "  simplenvim_1.2.3_linux_amd64.deb\n"))
			return
		}
		_, _ = w.Write(payload)
	}))
	defer badSrv.Close()
	rel.Assets[0].BrowserDownloadURL = badSrv.URL + "/SHA256SUMS.txt"
	rel.Assets[1].BrowserDownloadURL = badSrv.URL + "/simplenvim_1.2.3_linux_amd64.deb"
	if _, err := downloadUpdateAsset(rel, rel.Assets[1], t.TempDir(), "1.2.2"); err == nil {
		t.Fatal("accepted a bad checksum")
	}
}

func TestUpdateInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v1.3.0","assets":[]}`))
	}))
	defer srv.Close()

	a := &App{options: Options{Version: "1.2.3"}, versionCheckURL: srv.URL}
	info := a.updateInfo("stable")
	if info["err"] != "" || info["current"] != "1.2.3" || info["latest"] != "v1.3.0" || info["same"] != "" {
		t.Fatalf("updateInfo = %v", info)
	}
	a.options.Version = "v1.3.0"
	if info := a.updateInfo("stable"); info["same"] != "1" {
		t.Fatalf("same-version updateInfo = %v", info)
	}

	nightlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name":"v1.3.0"},
			{"tag_name":"nightly-20261229"},
			{"tag_name":"nightly-20261230"}
		]`))
	}))
	defer nightlySrv.Close()
	na := &App{options: Options{Version: "nightly-20261230"}, nightlyCheckURL: nightlySrv.URL}
	ninfo := na.updateInfo("nightly")
	if ninfo["err"] != "" || ninfo["latest"] != "nightly-20261230" || ninfo["same"] != "1" {
		t.Fatalf("nightly updateInfo = %v", ninfo)
	}
}

func TestUpdateInfoError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	a := &App{options: Options{Version: "1.0.0"}, versionCheckURL: srv.URL}
	if info := a.updateInfo("stable"); !strings.Contains(info["err"], "SnvimUpdate:") {
		t.Fatalf("updateInfo = %v, want error", info)
	}
}

func TestScanUpdateRequestCanceled(t *testing.T) {
	dir := t.TempDir()
	a := &App{instanceDir: dir}
	id := "target"
	reqID := "req1"
	path := filepath.Join(dir, "request-"+id+"-"+reqID+".json")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	a.scanUpdateRequests(dir, id)
	deadline := time.Now().Add(2 * time.Second)
	canceled := filepath.Join(dir, "canceled-"+reqID)
	for {
		if _, err := os.Stat(canceled); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("request did not produce a canceled response")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("request file still exists: %v", err)
	}
}

func TestListInstancesSkipsDeadAndSelf(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, info instanceInfo) {
		data, _ := json.Marshal(info)
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("instance-1-self.json", instanceInfo{PID: os.Getpid(), ID: "self"})
	write("instance-2-dead.json", instanceInfo{PID: 99999999, ID: "dead"})
	got := listInstances(dir, "self")
	if len(got) != 0 {
		t.Fatalf("listInstances = %v, want none", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "instance-2-dead.json")); !os.IsNotExist(err) {
		t.Fatal("dead instance file was not removed")
	}
}

func TestUpdateCommandDefined(t *testing.T) {
	path, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not found on PATH")
	}
	proc, err := nvimproc.Spawn(path, []string{"-u", "NONE", "-n"}, nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = proc.Nvim.Close()
		<-proc.Exited
	})
	a := &App{proc: proc}
	a.installUpdateCmd()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var exists int
		err = proc.Nvim.Eval("exists(':SnvimUpdate')", &exists)
		if err == nil && exists == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("SnvimUpdate not defined: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var nightlyExists int
	if err := proc.Nvim.Eval("exists(':SnvimUpdateNightly')", &nightlyExists); err != nil || nightlyExists != 2 {
		t.Fatalf("SnvimUpdateNightly not defined: %v (%d)", err, nightlyExists)
	}
}

func TestUpdateCommandsUseOwnMode(t *testing.T) {
	path, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not found on PATH")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v9.9.9","assets":[]}`))
		case "/nightly":
			_, _ = w.Write([]byte(`[{"tag_name":"nightly-20990101","assets":[]}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	proc, err := nvimproc.Spawn(path, []string{"-u", "NONE", "-n"}, nil, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = proc.Nvim.Close()
		<-proc.Exited
	})

	a := &App{
		proc:            proc,
		options:         Options{Version: "1.0.0"},
		versionCheckURL: srv.URL + "/latest",
		nightlyCheckURL: srv.URL + "/nightly",
	}
	a.installUpdateCmd()

	deadline := time.Now().Add(5 * time.Second)
	for {
		var stable, nightly int
		err = proc.Nvim.Eval("exists(':SnvimUpdate')", &stable)
		if err == nil && stable == 2 {
			if err = proc.Nvim.Eval("exists(':SnvimUpdateNightly')", &nightly); err == nil && nightly == 2 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("update commands not defined: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := proc.Nvim.ExecLua(`vim.fn.confirm = function(msg) _G.snv_prompt = msg; return 2 end`, nil); err != nil {
		t.Fatal(err)
	}

	runPrompt := func(cmd string) string {
		t.Helper()
		if _, err := proc.Nvim.Exec(cmd, true); err != nil {
			t.Fatalf(":%s: %v", cmd, err)
		}
		var prompt string
		if err := proc.Nvim.ExecLua("return _G.snv_prompt", &prompt); err != nil {
			t.Fatal(err)
		}
		return prompt
	}

	prompt := runPrompt(updateCmd)
	if !strings.Contains(prompt, "v9.9.9") || strings.Contains(prompt, "nightly") {
		t.Fatalf("SnvimUpdate prompt = %q, want official release", prompt)
	}
	prompt = runPrompt(updateNightlyCmd)
	if !strings.Contains(prompt, "nightly-20990101") || strings.Contains(prompt, "v9.9.9") {
		t.Fatalf("SnvimUpdateNightly prompt = %q, want nightly build", prompt)
	}
}
