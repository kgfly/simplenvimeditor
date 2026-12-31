package editorapp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstanceWatcherAndRequestClose(t *testing.T) {
	root := t.TempDir()
	target := &App{instanceDir: root}
	stop := target.startInstanceWatcher()
	id := target.getInstanceID()
	if id == "" {
		t.Fatal("instance ID not set")
	}
	info := instanceInfo{PID: os.Getpid(), ID: id}

	canceled, err := requestInstanceClose(root, info, 2*time.Second)
	if err != nil || !canceled {
		t.Fatalf("requestInstanceClose = %v, %v; want canceled", canceled, err)
	}

	// A dead target exits immediately (not canceled).
	if canceled, err := requestInstanceClose(root, instanceInfo{PID: 99999999, ID: "dead"}, time.Second); err != nil || canceled {
		t.Fatalf("dead request = %v, %v", canceled, err)
	}

	// A live target with no watcher times out.
	if _, err := requestInstanceClose(root, instanceInfo{PID: os.Getpid(), ID: "no-watcher"}, 150*time.Millisecond); err == nil {
		t.Fatal("timeout not reported")
	}

	// Missing root is a write error.
	if _, err := requestInstanceClose(filepath.Join(root, "missing"), info, time.Second); err == nil {
		t.Fatal("write error not reported")
	}

	stop()
	if _, err := os.Stat(filepath.Join(root, "instance-"+itoa(os.Getpid())+"-"+id+".json")); !os.IsNotExist(err) {
		t.Fatalf("registry file still exists: %v", err)
	}
	if target.getInstanceID() != "" {
		t.Fatal("instance ID not cleared")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestScanUpdateRequestsBusy(t *testing.T) {
	dir := t.TempDir()
	a := &App{instanceDir: dir}
	a.closingForUpdate.Store(true)
	defer a.closingForUpdate.Store(false)
	if err := os.WriteFile(filepath.Join(dir, "request-target-req1.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	a.scanUpdateRequests(dir, "target")
	if _, err := os.Stat(filepath.Join(dir, "canceled-req1")); err != nil {
		t.Fatalf("busy request did not get canceled response: %v", err)
	}
}

func TestListInstancesEdges(t *testing.T) {
	dir := t.TempDir()
	// Invalid JSON, missing ID, and non-instance files are ignored.
	_ = os.WriteFile(filepath.Join(dir, "instance-bad.json"), []byte("bad"), 0600)
	for name, info := range map[string]instanceInfo{
		"instance-no-id.json": {PID: os.Getpid(), ID: ""},
		"instance-self.json":  {PID: os.Getpid(), ID: "self"},
	} {
		data, _ := json.Marshal(info)
		_ = os.WriteFile(filepath.Join(dir, name), data, 0600)
	}
	_ = os.WriteFile(filepath.Join(dir, "other.txt"), []byte("x"), 0600)
	if got := listInstances(dir, "self"); len(got) != 0 {
		t.Fatalf("listInstances = %v", got)
	}
	if got := listInstances(filepath.Join(dir, "missing"), "self"); len(got) != 0 {
		t.Fatalf("missing dir list = %v", got)
	}
}

func TestInstanceRootDefault(t *testing.T) {
	a := &App{}
	if root := a.instanceRoot(); root == "" {
		t.Fatal("empty instance root")
	}
	a.instanceDir = "/tmp/custom-instances"
	if got := a.instanceRoot(); got != a.instanceDir {
		t.Fatalf("instanceRoot = %q", got)
	}
}
