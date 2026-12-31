package editorapp

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	instancePoll = 100 * time.Millisecond
	instanceWait = 10 * time.Minute
)

type instanceInfo struct {
	PID int    `json:"pid"`
	ID  string `json:"id"`
}

// instanceRoot is the per-user directory where running editors register so
// :SnvimUpdate can find and close them sequentially.
func (a *App) setInstanceID(id string) {
	a.instanceMu.Lock()
	a.instanceID = id
	a.instanceMu.Unlock()
}

func (a *App) getInstanceID() string {
	a.instanceMu.Lock()
	defer a.instanceMu.Unlock()
	return a.instanceID
}

func (a *App) instanceRoot() string {
	if a.instanceDir != "" {
		return a.instanceDir
	}
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "simplenvim", "instances")
}

func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// startInstanceWatcher registers this editor and watches for update close
// requests from another instance. The returned function unregisters it.
func (a *App) startInstanceWatcher() func() {
	root := a.instanceRoot()
	if err := os.MkdirAll(root, 0700); err != nil {
		return func() {}
	}
	id := randomID()
	info := instanceInfo{PID: os.Getpid(), ID: id}
	data, err := json.Marshal(info)
	if err != nil {
		return func() {}
	}
	path := filepath.Join(root, fmt.Sprintf("instance-%d-%s.json", info.PID, id))
	if err := os.WriteFile(path, data, 0600); err != nil {
		return func() {}
	}
	a.setInstanceID(id)

	done := make(chan struct{})
	go a.watchUpdateRequests(root, id, done)
	return func() {
		close(done)
		_ = os.Remove(path)
		a.setInstanceID("")
	}
}

func (a *App) watchUpdateRequests(root, id string, done <-chan struct{}) {
	ticker := time.NewTicker(instancePoll)
	defer ticker.Stop()
	for {
		a.scanUpdateRequests(root, id)
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

func (a *App) scanUpdateRequests(root, id string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	prefix := "request-" + id + "-"
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		reqID := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			continue
		}
		if !a.closingForUpdate.CompareAndSwap(false, true) {
			writeCanceled(root, reqID)
			continue
		}
		go a.closeForUpdate(root, reqID)
		break
	}
}

func (a *App) closeForUpdate(root, reqID string) {
	defer a.closingForUpdate.Store(false)
	proc := a.getProc()
	if proc == nil {
		writeCanceled(root, reqID)
		return
	}
	canceled := proc.RequestQuitForUpdate()
	select {
	case <-canceled:
		writeCanceled(root, reqID)
	case <-proc.Exited:
	}
}

func writeCanceled(root, reqID string) {
	_ = os.WriteFile(filepath.Join(root, "canceled-"+reqID), []byte("1"), 0600)
}

func listInstances(root, selfID string) []instanceInfo {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var list []instanceInfo
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "instance-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(root, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var info instanceInfo
		if err := json.Unmarshal(data, &info); err != nil || info.ID == "" || info.PID <= 0 {
			continue
		}
		if info.ID == selfID || info.PID == os.Getpid() {
			continue
		}
		if !processAlive(info.PID) {
			_ = os.Remove(path)
			continue
		}
		list = append(list, info)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PID < list[j].PID })
	return list
}

// requestInstanceClose asks one editor to quit with its normal confirm qa
// prompt and waits for it to exit or report that the user canceled.
func requestInstanceClose(root string, target instanceInfo, timeout time.Duration) (bool, error) {
	reqID := randomID()
	reqName := "request-" + target.ID + "-" + reqID + ".json"
	reqPath := filepath.Join(root, reqName)
	canceledPath := filepath.Join(root, "canceled-"+reqID)
	payload, _ := json.Marshal(map[string]any{"from_pid": os.Getpid(), "id": reqID})
	tmp := reqPath + ".tmp"
	if err := os.WriteFile(tmp, payload, 0600); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, reqPath); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	defer os.Remove(reqPath)
	defer os.Remove(canceledPath)

	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(canceledPath); err == nil {
			return true, nil
		}
		if !processAlive(target.PID) {
			return false, nil
		}
		if time.Now().After(deadline) {
			return false, fmt.Errorf("timed out waiting for another SimpleNvimEditor window to close")
		}
		time.Sleep(instancePoll)
	}
}
