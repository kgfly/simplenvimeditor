package editorapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kgfly/SimpleNvimEditor/internal/nvimproc"
)

const (
	updateCmd          = "SnvimUpdate"
	updateNightlyCmd   = "SnvimUpdateNightly"
	oldNightlyCmd      = "Snvimupdatenightly"
	updateInfoMethod   = "simplenvim_update_info"
	updateStartMethod  = "simplenvim_update_start"
	updateSumsAsset    = "SHA256SUMS.txt"
	UpdateHelperFlag   = "--snvim-apply-update"
	updateDownloadTime = 15 * time.Minute
	updateHelperWait   = 15 * time.Minute
)

var errUpdateHandedOff = errors.New("update handed off to helper")

// updateKind is the release asset family this OS can install.
type updateKind struct {
	Name   string
	Suffix string
}

// updateHelperConfig is written by a Windows editor before it exits and read
// by the detached helper that runs the installer.
type updateHelperConfig struct {
	HostPID    int      `json:"host_pid"`
	CancelFile string   `json:"cancel_file"`
	SetupPath  string   `json:"setup_path"`
	ExePath    string   `json:"exe_path"`
	Args       []string `json:"args"`
	WorkDir    string   `json:"work_dir"`
	TempDir    string   `json:"temp_dir"`
}

// updateCmdLua defines :SnvimUpdate and :SnvimUpdateNightly in Nvim. The
// confirmation happens in Nvim so it appears in the editor window;
// downloading and installation run asynchronously on the Go side.
const updateCmdLua = `
local chan = ...
local commands = {
  { name = '` + updateCmd + `', mode = 'stable' },
  { name = '` + updateNightlyCmd + `', mode = 'nightly' },
  { name = '` + oldNightlyCmd + `', mode = 'nightly' },
}
local function make_command(cmd)
  return function()
    local ok, info = pcall(vim.rpcrequest, chan, '` + updateInfoMethod + `', cmd.mode)
    if not ok then
      vim.notify(cmd.name .. ': ' .. tostring(info), vim.log.levels.ERROR)
      return
    end
    if info.err then
      vim.notify(info.err, vim.log.levels.ERROR)
      return
    end
    local what = cmd.mode == 'nightly' and 'nightly build' or 'version'
    local prompt
    if info.same == '1' then
      prompt = string.format('last %s has been installed. do you want to reinstall?', what)
    else
      prompt = string.format(
        'current version: %s. last %s: %s. do you want to update to the last %s?',
        info.current, what, info.latest, what)
    end
    if vim.fn.confirm(prompt, '&Yes\n&No', 2) ~= 1 then
      vim.notify(cmd.name .. ': canceled')
      return
    end
    local ok2, r = pcall(vim.rpcrequest, chan, '` + updateStartMethod + `', cmd.mode)
    if not ok2 then
      vim.notify(cmd.name .. ': ' .. tostring(r), vim.log.levels.ERROR)
      return
    end
    if r.err then
      vim.notify(r.err, vim.log.levels.ERROR)
    else
      vim.notify(r.msg)
    end
  end
end
local function define()
  for _, cmd in ipairs(commands) do
    if vim.fn.exists(':' .. cmd.name) ~= 2 then
      vim.api.nvim_create_user_command(cmd.name, make_command(cmd), {
        nargs = 0,
        desc = 'Update SimpleNvimEditor to the latest GitHub release',
      })
    end
  end
end
if vim.v.vim_did_enter == 1 then
  define()
else
  vim.api.nvim_create_autocmd('VimEnter', { once = true, callback = define })
end
`

func (a *App) stableReleaseURL() string {
	if a.versionCheckURL != "" {
		return a.versionCheckURL
	}
	return latestReleaseURL
}

func (a *App) nightlyReleaseListURL() string {
	if a.nightlyCheckURL != "" {
		return a.nightlyCheckURL
	}
	return releasesListURL
}

func updateCmdFor(mode string) string {
	if mode == "nightly" {
		return updateNightlyCmd
	}
	return updateCmd
}

func (a *App) fetchUpdateRelease(mode, current string) (githubRelease, error) {
	if mode == "nightly" {
		var releases []githubRelease
		if err := githubGetJSON(a.nightlyReleaseListURL(), current, &releases); err != nil {
			return githubRelease{}, err
		}
		latestTag := ""
		var latest githubRelease
		for _, release := range releases {
			tag := strings.TrimSpace(release.TagName)
			if release.Draft || !strings.HasPrefix(tag, "nightly-") {
				continue
			}
			if tag > latestTag {
				latestTag = tag
				latest = release
			}
		}
		if latestTag == "" {
			return githubRelease{}, fmt.Errorf("GitHub has no nightly release")
		}
		latest.TagName = latestTag
		return latest, nil
	}
	return fetchLatestRelease(a.stableReleaseURL(), current)
}

func (a *App) updateInfo(mode string) map[string]string {
	cmdName := updateCmdFor(mode)
	current := a.installedVersion()
	release, err := a.fetchUpdateRelease(mode, current)
	if err != nil {
		return map[string]string{"err": cmdName + ": checking latest version on GitHub: " + err.Error()}
	}
	latest := strings.TrimSpace(release.TagName)
	if latest == "" {
		return map[string]string{"err": cmdName + ": latest GitHub release has no tag"}
	}
	info := map[string]string{"current": current, "latest": latest}
	if sameVersion(current, latest) {
		info["same"] = "1"
	}
	return info
}

func sameVersion(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "v")
		return s
	}
	return norm(a) == norm(b)
}

func releaseAssetFor(release githubRelease, kind updateKind) (releaseAsset, error) {
	for _, asset := range release.Assets {
		if strings.HasSuffix(asset.Name, kind.Suffix) {
			return asset, nil
		}
	}
	return releaseAsset{}, fmt.Errorf("release %s has no %s asset", release.TagName, kind.Suffix)
}

// installUpdateCmd serves the update RPC requests and defines the commands
// in Nvim.
func (a *App) installUpdateCmd() {
	_ = a.proc.HandleRequest(updateInfoMethod, func(mode string) (map[string]string, error) {
		return a.updateInfo(mode), nil
	})
	_ = a.proc.HandleRequest(updateStartMethod, func(mode string) (map[string]string, error) {
		cmdName := updateCmdFor(mode)
		if !a.updating.CompareAndSwap(false, true) {
			return map[string]string{"err": cmdName + ": an update is already in progress"}, nil
		}
		go a.runUpdate(mode)
		return map[string]string{"msg": cmdName + ": starting update"}, nil
	})
	a.proc.ExecLua(updateCmdLua)
}

func (a *App) currentUpdateKind() (updateKind, error) {
	if a.updateKindFn != nil {
		return a.updateKindFn()
	}
	return platformUpdateKind()
}

func (a *App) applyDownloadedUpdate(kind updateKind, assetPath, version, tempDir string) error {
	if a.updateInstallFn != nil {
		return a.updateInstallFn(a, kind, assetPath, version, tempDir)
	}
	return installUpdate(a, kind, assetPath, version, tempDir)
}

func (a *App) runUpdate(mode string) {
	defer a.updating.Store(false)

	cmdName := updateCmdFor(mode)
	current := a.installedVersion()
	release, err := a.fetchUpdateRelease(mode, current)
	if err != nil {
		a.notifyLua(cmdName+": checking latest version on GitHub: "+err.Error(), true)
		return
	}
	latest := strings.TrimSpace(release.TagName)
	if latest == "" {
		a.notifyLua(cmdName+": latest GitHub release has no tag", true)
		return
	}

	kind, err := a.currentUpdateKind()
	if err != nil {
		a.notifyLua(cmdName+": "+err.Error(), true)
		return
	}
	asset, err := releaseAssetFor(release, kind)
	if err != nil {
		a.notifyLua(cmdName+": "+err.Error(), true)
		return
	}

	tempDir, err := os.MkdirTemp("", "simplenvim-update-*")
	if err != nil {
		a.notifyLua(cmdName+": "+err.Error(), true)
		return
	}
	assetPath, err := downloadUpdateAsset(release, asset, tempDir, current)
	if err != nil {
		_ = os.RemoveAll(tempDir)
		a.notifyLua(cmdName+": "+err.Error(), true)
		return
	}

	a.notifyLua(cmdName+": downloaded "+asset.Name, false)
	err = a.applyDownloadedUpdate(kind, assetPath, latest, tempDir)
	if errors.Is(err, errUpdateHandedOff) {
		// A detached helper owns tempDir and will clean it up.
		return
	}
	if err != nil {
		_ = os.RemoveAll(tempDir)
		a.notifyLua(cmdName+": "+err.Error(), true)
		return
	}
	_ = os.RemoveAll(tempDir)
	a.notifyLua(cmdName+": updated to "+latest+". Restart SimpleNvimEditor to use it.", false)
}

func downloadUpdateAsset(release githubRelease, asset releaseAsset, tempDir, current string) (string, error) {
	var sums *releaseAsset
	for i := range release.Assets {
		if release.Assets[i].Name == updateSumsAsset {
			sums = &release.Assets[i]
			break
		}
	}
	if sums == nil {
		return "", fmt.Errorf("release %s has no %s asset", release.TagName, updateSumsAsset)
	}

	sumsPath := filepath.Join(tempDir, updateSumsAsset)
	if err := downloadFile(sums.BrowserDownloadURL, sumsPath, current, 1<<20); err != nil {
		return "", fmt.Errorf("download %s: %w", updateSumsAsset, err)
	}
	assetPath := filepath.Join(tempDir, filepath.Base(asset.Name))
	if err := downloadFile(asset.BrowserDownloadURL, assetPath, current, 1<<30); err != nil {
		return "", fmt.Errorf("download %s: %w", asset.Name, err)
	}

	want, err := checksumFor(sumsPath, asset.Name)
	if err != nil {
		return "", err
	}
	got, err := fileSHA256(assetPath)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(want, got) {
		return "", fmt.Errorf("%s checksum mismatch: got %s, want %s", asset.Name, got, want)
	}
	return assetPath, nil
}

func downloadFile(url, path, current string, maxBytes int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), updateDownloadTime)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "simplenvim/"+current)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %s", resp.Status)
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	limit := io.Reader(resp.Body)
	if maxBytes > 0 {
		limit = io.LimitReader(resp.Body, maxBytes+1)
	}
	n, copyErr := io.Copy(f, limit)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if maxBytes > 0 && n > maxBytes {
		return fmt.Errorf("file is too large")
	}
	return nil
}

func checksumFor(sumsPath, name string) (string, error) {
	data, err := os.ReadFile(sumsPath)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == name {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("%s has no checksum for %s", updateSumsAsset, name)
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (a *App) setProc(proc *nvimproc.Process) {
	a.procMu.Lock()
	a.proc = proc
	a.procMu.Unlock()
}

func (a *App) getProc() *nvimproc.Process {
	a.procMu.Lock()
	defer a.procMu.Unlock()
	return a.proc
}

func (a *App) notifyLua(msg string, isErr bool) {
	proc := a.getProc()
	if proc == nil {
		return
	}
	level := "vim.log.levels.INFO"
	if isErr {
		level = "vim.log.levels.ERROR"
	}
	proc.ExecLua("vim.notify(" + luaQuote(msg) + ", " + level + ")")
}

func luaQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '\n':
			b.WriteString("\\n")
		case c == '\r':
			b.WriteString("\\r")
		case c == '\t':
			b.WriteString("\\t")
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// RunUpdateHelper is the detached process that waits for the editor to exit,
// runs the downloaded installer, and relaunches the new binary.
func RunUpdateHelper(configPath string) error {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var cfg updateHelperConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	_ = os.Remove(configPath)

	deadline := time.Now().Add(updateHelperWait)
	for {
		if _, err := os.Stat(cfg.CancelFile); err == nil {
			_ = os.RemoveAll(cfg.TempDir)
			return nil
		}
		if !processAlive(cfg.HostPID) {
			break
		}
		if time.Now().After(deadline) {
			_ = os.RemoveAll(cfg.TempDir)
			return fmt.Errorf("timed out waiting for SimpleNvimEditor to exit")
		}
		time.Sleep(100 * time.Millisecond)
	}

	cmd := exec.Command(cfg.SetupPath, "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART")
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(cfg.TempDir)
		return fmt.Errorf("run installer: %w", err)
	}
	if cfg.ExePath != "" {
		launch := exec.Command(cfg.ExePath, cfg.Args...)
		if cfg.WorkDir != "" {
			launch.Dir = cfg.WorkDir
		}
		_ = launch.Start()
	}
	_ = os.RemoveAll(cfg.TempDir)
	return nil
}
