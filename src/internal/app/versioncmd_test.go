package editorapp

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kgfly/SimpleNvimEditor/internal/nvimproc"
)

func TestFetchLatestVersion(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{"tag_name":" v1.2.3 "}`))
	}))
	defer srv.Close()

	got, err := fetchLatestVersion(srv.URL, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if got != "v1.2.3" {
		t.Fatalf("latest = %q, want v1.2.3", got)
	}
	if gotUA != "simplenvim/1.0.0" {
		t.Fatalf("User-Agent = %q", gotUA)
	}
}

func TestFetchLatestVersionErrors(t *testing.T) {
	for _, tt := range []struct {
		name string
		code int
		body string
	}{
		{"status", http.StatusForbidden, `{"message":"rate limited"}`},
		{"json", http.StatusOK, `not json`},
		{"empty tag", http.StatusOK, `{"tag_name":"  "}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			if _, err := fetchLatestVersion(srv.URL, "dev"); err == nil {
				t.Fatal("fetchLatestVersion succeeded")
			}
		})
	}
}

func TestFetchLatestNightly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"tag_name":"v4.1.2"},
			{"tag_name":"nightly-20261229"},
			{"tag_name":"nightly-20261230"},
			{"tag_name":"nightly-20261228"}
		]`))
	}))
	defer srv.Close()
	got, err := fetchLatestNightly(srv.URL, "dev")
	if err != nil || got != "nightly-20261230" {
		t.Fatalf("fetchLatestNightly = %q, %v", got, err)
	}
}

func TestCheckVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_, _ = w.Write([]byte(`[{"tag_name":"nightly-20261230"}]`))
			return
		}
		_, _ = w.Write([]byte(`{"tag_name":"v9.9.9"}`))
	}))
	defer srv.Close()

	a := &App{options: Options{Version: "1.2.3"}, versionCheckURL: srv.URL, nightlyCheckURL: srv.URL + "/releases"}
	msg, failed := a.checkVersion()
	if failed {
		t.Fatalf("checkVersion failed: %s", msg)
	}
	if !strings.Contains(msg, "1.2.3") || !strings.Contains(msg, "v9.9.9") ||
		!strings.Contains(msg, "nightly-20261230") || !strings.Contains(msg, "official") || !strings.Contains(msg, "nightly") {
		t.Fatalf("checkVersion = %q, want current, official, and nightly versions", msg)
	}

	a = &App{options: Options{}, versionCheckURL: srv.URL, nightlyCheckURL: srv.URL + "/releases"}
	msg, failed = a.checkVersion()
	if failed || !strings.Contains(msg, "dev") || !strings.Contains(msg, "v9.9.9") || !strings.Contains(msg, "nightly-20261230") {
		t.Fatalf("checkVersion with empty version = %q, %v", msg, failed)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	a = &App{options: Options{Version: "1.2.3"}, versionCheckURL: bad.URL, nightlyCheckURL: bad.URL + "/releases"}
	msg, failed = a.checkVersion()
	if !failed || !strings.Contains(msg, "1.2.3") || !strings.Contains(msg, "failed") {
		t.Fatalf("checkVersion on failure = %q, %v", msg, failed)
	}
}

func TestVersionCommand(t *testing.T) {
	path, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim not found on PATH")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases" {
			_, _ = w.Write([]byte(`[{"tag_name":"nightly-20261230"}]`))
			return
		}
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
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
		versionCheckURL: srv.URL,
		nightlyCheckURL: srv.URL + "/releases",
	}
	a.installVersionCmd()

	var out string
	deadline := time.Now().Add(5 * time.Second)
	for {
		out, err = proc.Nvim.Exec(versionCmd, true)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf(":%s: %v", versionCmd, err)
	}
	if !strings.Contains(out, "1.0.0") || !strings.Contains(out, "v2.0.0") || !strings.Contains(out, "nightly-20261230") {
		t.Fatalf(":%s printed %q, want current, official, and nightly versions", versionCmd, out)
	}
}
