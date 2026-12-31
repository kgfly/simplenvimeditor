//go:build windows

package editorapp

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
)

func platformUpdateKind() (updateKind, error) {
	return updateKind{Name: "setup", Suffix: "_windows_" + runtime.GOARCH + "-setup.exe"}, nil
}

func installUpdate(a *App, _ updateKind, assetPath, _ string, tempDir string) error {
	root := a.instanceRoot()
	others := listInstances(root, a.getInstanceID())
	if len(others) > 0 {
		a.notifyLua(updateCmd+": closing "+strconv.Itoa(len(others))+" other SimpleNvimEditor window(s)...", false)
	}
	for _, target := range others {
		canceled, err := requestInstanceClose(root, target, instanceWait)
		if err != nil {
			return err
		}
		if canceled {
			return fmt.Errorf("update canceled: another SimpleNvimEditor window stayed open")
		}
	}

	cancelFile, err := spawnUpdateHelper(a, tempDir, assetPath)
	if err != nil {
		return err
	}
	proc := a.getProc()
	if proc == nil {
		_ = os.WriteFile(cancelFile, []byte("cancel"), 0600)
		a.notifyLua(updateCmd+": canceled", false)
		return errUpdateHandedOff
	}
	canceled := proc.RequestQuitForUpdate()
	select {
	case <-canceled:
		_ = os.WriteFile(cancelFile, []byte("cancel"), 0600)
		a.notifyLua(updateCmd+": canceled", false)
		return errUpdateHandedOff
	case <-proc.Exited:
		return errUpdateHandedOff
	}
}

func spawnUpdateHelper(a *App, tempDir, setupPath string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	helper := filepath.Join(os.TempDir(), fmt.Sprintf("simplenvim-update-helper-%d-%s.exe", os.Getpid(), randomID()))
	if err := copyFile(exe, helper, 0700); err != nil {
		return "", fmt.Errorf("copy update helper: %w", err)
	}
	workDir, _ := os.Getwd()
	cancelFile := filepath.Join(tempDir, "cancel")
	cfg := updateHelperConfig{
		HostPID:    os.Getpid(),
		CancelFile: cancelFile,
		SetupPath:  setupPath,
		ExePath:    exe,
		Args:       append([]string(nil), a.options.LaunchArgs...),
		WorkDir:    workDir,
		TempDir:    tempDir,
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		_ = os.Remove(helper)
		return "", err
	}
	cfgPath := filepath.Join(tempDir, "helper.json")
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		_ = os.Remove(helper)
		return "", err
	}
	cmd := exec.Command(helper, UpdateHelperFlag, cfgPath)
	cmd.Dir = workDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008 | 0x00000200, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(helper)
		return "", fmt.Errorf("start update helper: %w", err)
	}
	_ = cmd.Process.Release()
	return cancelFile, nil
}
