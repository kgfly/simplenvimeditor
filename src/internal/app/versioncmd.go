package editorapp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// versionCmd is the Nvim command that reports the installed and latest versions.
const versionCmd = "SnvimCheckVersion"

// oldVersionCmd is the earlier lower-case name, kept as an alias.
const oldVersionCmd = "Snvimcheckversion"

// versionCmdMethod is the RPC method behind :SnvimCheckVersion.
const versionCmdMethod = "simplenvim_checkversion"

const (
	latestReleaseURL    = "https://api.github.com/repos/kgfly/SimpleNvimEditor/releases/latest"
	releasesListURL     = "https://api.github.com/repos/kgfly/SimpleNvimEditor/releases?per_page=20"
	versionCheckTimeout = 10 * time.Second
)

// versionCmdLua defines :SnvimCheckVersion in Nvim. It runs with this
// client's channel ID as its argument, and leaves alone a command of that
// name the user already defined.
const versionCmdLua = `
local chan = ...
local names = { '` + versionCmd + `', '` + oldVersionCmd + `' }
local function define()
  for _, name in ipairs(names) do
    if vim.fn.exists(':' .. name) ~= 2 then
      vim.api.nvim_create_user_command(name, function()
        local ok, r = pcall(vim.rpcrequest, chan, '` + versionCmdMethod + `')
        if not ok then
          r = { err = tostring(r) }
        end
        if r.err then
          vim.notify(r.err, vim.log.levels.ERROR)
        else
          vim.notify(r.msg)
        end
      end, {
        nargs = 0,
        desc = 'Show this SimpleNvimEditor version and the latest GitHub release',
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

func (a *App) installedVersion() string {
	if a.options.Version == "" {
		return "dev"
	}
	return a.options.Version
}

// checkVersion returns the message for :SnvimCheckVersion and whether it
// should be reported as an error.
func (a *App) checkVersion() (string, bool) {
	current := a.installedVersion()
	official, officialErr := fetchLatestVersion(a.stableReleaseURL(), current)
	nightly, nightlyErr := fetchLatestNightly(a.nightlyReleaseListURL(), current)
	parts := []string{versionCmd + ": current version " + current}
	failed := false
	if officialErr != nil {
		parts = append(parts, "latest official release check failed: "+officialErr.Error())
		failed = true
	} else {
		parts = append(parts, "latest official release "+official)
	}
	if nightlyErr != nil {
		parts = append(parts, "latest nightly build check failed: "+nightlyErr.Error())
		failed = true
	} else {
		parts = append(parts, "latest nightly build "+nightly)
	}
	return strings.Join(parts, "; "), failed
}

type releaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type githubRelease struct {
	TagName    string         `json:"tag_name"`
	Prerelease bool           `json:"prerelease"`
	Draft      bool           `json:"draft"`
	Assets     []releaseAsset `json:"assets"`
}

// fetchLatestVersion asks the GitHub releases API for the latest stable
// release tag.
func fetchLatestVersion(url, current string) (string, error) {
	release, err := fetchLatestRelease(url, current)
	if err != nil {
		return "", err
	}
	tag := strings.TrimSpace(release.TagName)
	if tag == "" {
		return "", fmt.Errorf("GitHub release has no tag")
	}
	return tag, nil
}

func fetchLatestRelease(url, current string) (githubRelease, error) {
	var release githubRelease
	if err := githubGetJSON(url, current, &release); err != nil {
		return githubRelease{}, err
	}
	return release, nil
}

// fetchLatestNightly picks the newest nightly-YYYYMMDD prerelease from the
// GitHub releases list, skipping stable releases and drafts.
func fetchLatestNightly(url, current string) (string, error) {
	var releases []githubRelease
	if err := githubGetJSON(url, current, &releases); err != nil {
		return "", err
	}
	latest := ""
	for _, release := range releases {
		tag := strings.TrimSpace(release.TagName)
		if release.Draft || !strings.HasPrefix(tag, "nightly-") {
			continue
		}
		if tag > latest {
			latest = tag
		}
	}
	if latest == "" {
		return "", fmt.Errorf("GitHub has no nightly release")
	}
	return latest, nil
}

func githubGetJSON(url, current string, dst any) error {
	ctx, cancel := context.WithTimeout(context.Background(), versionCheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "simplenvim/"+current)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API returned %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(dst); err != nil {
		return fmt.Errorf("decode GitHub response: %w", err)
	}
	return nil
}

// installVersionCmd serves the :SnvimCheckVersion request and defines the
// command in Nvim.
func (a *App) installVersionCmd() {
	_ = a.proc.HandleRequest(versionCmdMethod, func() (map[string]string, error) {
		msg, failed := a.checkVersion()
		if failed {
			return map[string]string{"err": msg}, nil
		}
		return map[string]string{"msg": msg}, nil
	})
	a.proc.ExecLua(versionCmdLua)
}
