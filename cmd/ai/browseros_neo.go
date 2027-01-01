package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"legendu.net/icon/utils"
)

const (
	browserOSNeoRepo            = "browseros-ai/BrowserOS"
	browserOSNeoTagPrefix       = "browserclaw/"
	defaultBrowserOSNeoAppDir   = "~/Applications"
	browserOSNeoAppImageName    = "browseros_neo.AppImage"
	browserOSNeoReleasesPerPage = 100
	browserOSNeoMaxPages        = 5
	browserOSNeoExecPerm        = 0o755
	browserOSNeoDirPerm         = 0o755
	browserOSNeoHTTPRetry       = 3
	browserOSNeoHTTPWaitSeconds = 120
)

var (
	// Package-level seams for unit tests.
	browserOSNeoIsLinux      = utils.IsLinux
	browserOSNeoArch         = func() string { return runtime.GOARCH }
	browserOSNeoHTTPGet      = defaultBrowserOSNeoHTTPGet
	browserOSNeoDownloadFile = defaultBrowserOSNeoDownloadFile
	browserOSNeoRemove       = utils.RemoveAll
)

type browserOSNeoAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type browserOSNeoRelease struct {
	TagName    string              `json:"tag_name"`
	Draft      bool                `json:"draft"`
	Prerelease bool                `json:"prerelease"`
	Assets     []browserOSNeoAsset `json:"assets"`
}

func defaultBrowserOSNeoHTTPGet(url string) ([]byte, error) {
	return utils.HTTPGetAsBytes(url, browserOSNeoHTTPRetry, browserOSNeoHTTPWaitSeconds)
}

func defaultBrowserOSNeoDownloadFile(url, dst string) error {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("creating download request for %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("downloading %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("downloading %s: unexpected HTTP status %s", url, resp.Status)
	}
	out, err := os.Create(dst)
	if err != nil {
		return fmt.Errorf("creating destination file %s: %w", dst, err)
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		return fmt.Errorf("writing downloaded file %s: %w", dst, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("closing downloaded file %s: %w", dst, err)
	}
	return nil
}

func verifyBrowserOSNeoELF(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening downloaded file %s: %w", path, err)
	}
	defer f.Close()
	magic := []byte{0x7f, 'E', 'L', 'F'}
	buf := make([]byte, len(magic))
	n, err := io.ReadFull(f, buf)
	if err != nil || n != len(magic) || !bytes.Equal(buf, magic) {
		return fmt.Errorf("downloaded file %s is not a valid ELF AppImage", path)
	}
	return nil
}

func browserOSNeoArchToken(goarch string) (string, error) {
	switch goarch {
	case "amd64":
		return "x64", nil
	case "arm64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("unsupported architecture %q for BrowserOS neo AppImage", goarch)
	}
}

func matchBrowserOSNeoAppImage(assets []browserOSNeoAsset, archToken string) (browserOSNeoAsset, bool) {
	marker := "_" + archToken + "."
	for _, asset := range assets {
		if strings.HasSuffix(asset.Name, ".AppImage") &&
			strings.Contains(asset.Name, marker) &&
			asset.BrowserDownloadURL != "" {
			return asset, true
		}
	}
	return browserOSNeoAsset{}, false
}

func resolveBrowserOSNeoAssetByTag(version, archToken string) (string, browserOSNeoAsset, error) {
	tag := version
	if !strings.HasPrefix(tag, browserOSNeoTagPrefix) {
		tag = browserOSNeoTagPrefix + tag
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/releases/tags/%s", browserOSNeoRepo, tag)
	body, getErr := browserOSNeoHTTPGet(url)
	if getErr != nil {
		return "", browserOSNeoAsset{}, fmt.Errorf("fetching BrowserOS neo release %s: %w", tag, getErr)
	}
	var rel browserOSNeoRelease
	if unmarshalErr := json.Unmarshal(body, &rel); unmarshalErr != nil {
		return "", browserOSNeoAsset{}, fmt.Errorf("parsing BrowserOS neo release %s: %w", tag, unmarshalErr)
	}
	asset, ok := matchBrowserOSNeoAppImage(rel.Assets, archToken)
	if !ok {
		return "", browserOSNeoAsset{}, fmt.Errorf(
			"no Linux %s AppImage asset found in BrowserOS neo release %s",
			archToken,
			rel.TagName,
		)
	}
	return rel.TagName, asset, nil
}

func resolveLatestBrowserOSNeoAsset(archToken string) (string, browserOSNeoAsset, error) {
	for page := 1; page <= browserOSNeoMaxPages; page++ {
		url := fmt.Sprintf(
			"https://api.github.com/repos/%s/releases?per_page=%d&page=%d",
			browserOSNeoRepo,
			browserOSNeoReleasesPerPage,
			page,
		)
		body, getErr := browserOSNeoHTTPGet(url)
		if getErr != nil {
			return "", browserOSNeoAsset{}, fmt.Errorf("fetching BrowserOS neo releases page %d: %w", page, getErr)
		}
		var releases []browserOSNeoRelease
		if unmarshalErr := json.Unmarshal(body, &releases); unmarshalErr != nil {
			return "", browserOSNeoAsset{}, fmt.Errorf("parsing BrowserOS neo releases page %d: %w", page, unmarshalErr)
		}
		for _, rel := range releases {
			if rel.Draft || rel.Prerelease || !strings.HasPrefix(rel.TagName, browserOSNeoTagPrefix) {
				continue
			}
			if asset, ok := matchBrowserOSNeoAppImage(rel.Assets, archToken); ok {
				return rel.TagName, asset, nil
			}
		}
		if len(releases) < browserOSNeoReleasesPerPage {
			break
		}
	}

	return "", browserOSNeoAsset{}, fmt.Errorf(
		"no %s* release with a Linux %s AppImage asset found in %s",
		browserOSNeoTagPrefix,
		archToken,
		browserOSNeoRepo,
	)
}

func resolveBrowserOSNeoAsset(version, arch string) (string, browserOSNeoAsset, error) {
	archToken, err := browserOSNeoArchToken(arch)
	if err != nil {
		return "", browserOSNeoAsset{}, err
	}
	if trimmed := strings.TrimSpace(version); trimmed != "" {
		return resolveBrowserOSNeoAssetByTag(trimmed, archToken)
	}
	return resolveLatestBrowserOSNeoAsset(archToken)
}

func resolveBrowserOSNeoAppDir(appDir string) (string, error) {
	appDir = strings.TrimSpace(appDir)
	if appDir == "" {
		return "", errors.New("BrowserOS neo app-dir cannot be empty")
	}
	absDir, err := filepath.Abs(utils.NormalizePath(appDir))
	if err != nil {
		return "", fmt.Errorf("resolving app-dir %s: %w", appDir, err)
	}
	return absDir, nil
}

func installBrowserOSNeo(appDir, version string) error {
	if !browserOSNeoIsLinux() {
		return errors.New("BrowserOS neo AppImage installation is only supported on Linux")
	}
	absAppDir, err := resolveBrowserOSNeoAppDir(appDir)
	if err != nil {
		return err
	}
	tag, asset, err := resolveBrowserOSNeoAsset(version, browserOSNeoArch())
	if err != nil {
		return err
	}
	if mkdirErr := os.MkdirAll(absAppDir, browserOSNeoDirPerm); mkdirErr != nil {
		return fmt.Errorf("creating destination directory %s: %w", absAppDir, mkdirErr)
	}

	tmpFile, err := os.CreateTemp(absAppDir, ".browseros_neo-*.AppImage.tmp")
	if err != nil {
		return fmt.Errorf("creating temporary file in %s: %w", absAppDir, err)
	}
	tmpPath := tmpFile.Name()
	if closeErr := tmpFile.Close(); closeErr != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("closing temporary file %s: %w", tmpPath, closeErr)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if dlErr := browserOSNeoDownloadFile(asset.BrowserDownloadURL, tmpPath); dlErr != nil {
		return fmt.Errorf("downloading %s: %w", asset.Name, dlErr)
	}
	if verifyErr := verifyBrowserOSNeoELF(tmpPath); verifyErr != nil {
		return verifyErr
	}
	if chmodErr := os.Chmod(tmpPath, browserOSNeoExecPerm); chmodErr != nil {
		return fmt.Errorf("setting executable permissions on %s: %w", tmpPath, chmodErr)
	}
	dstPath := filepath.Join(absAppDir, browserOSNeoAppImageName)
	if renameErr := os.Rename(tmpPath, dstPath); renameErr != nil {
		return fmt.Errorf("installing %s to %s: %w", tmpPath, dstPath, renameErr)
	}
	committed = true
	log.Printf("Installed BrowserOS neo %s (%s) to %s\n", tag, asset.Name, dstPath)
	return nil
}

func uninstallBrowserOSNeo(appDir string) error {
	if !browserOSNeoIsLinux() {
		return errors.New("BrowserOS neo AppImage uninstallation is only supported on Linux")
	}
	absAppDir, err := resolveBrowserOSNeoAppDir(appDir)
	if err != nil {
		return err
	}
	browserOSNeoRemove(filepath.Join(absAppDir, browserOSNeoAppImageName))
	return nil
}

func runBrowserOSNeo(appDir, version string, installFlag, configFlag, uninstallFlag bool) error {
	if installFlag {
		if err := installBrowserOSNeo(appDir, version); err != nil {
			return err
		}
	}
	if configFlag {
		log.Println("No BrowserOS neo configuration in icon-data yet; skipping --config.")
	}
	if uninstallFlag {
		if err := uninstallBrowserOSNeo(appDir); err != nil {
			return err
		}
	}
	return nil
}

// Install and configure BrowserOS neo.
func browserOSNeo(cmd *cobra.Command, _ []string) {
	err := runBrowserOSNeo(
		utils.GetStringFlag(cmd, "app-dir"),
		utils.GetStringFlag(cmd, "version"),
		utils.GetBoolFlag(cmd, "install"),
		utils.GetBoolFlag(cmd, "config"),
		utils.GetBoolFlag(cmd, "uninstall"),
	)
	if err != nil {
		log.Fatal(err)
	}
}

func newBrowserOSNeoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "browseros-neo",
		Aliases: []string{"browseros_neo", "browserosneo", "neo"},
		Short:   "Install and configure BrowserOS neo.",
		Run:     browserOSNeo,
	}
	cmd.Flags().BoolP("install", "i", false, "Install BrowserOS neo.")
	cmd.Flags().BoolP("uninstall", "u", false, "Uninstall BrowserOS neo.")
	cmd.Flags().BoolP("config", "c", false, "Configure BrowserOS neo.")
	cmd.Flags().String("app-dir", defaultBrowserOSNeoAppDir, "Destination directory for the BrowserOS neo AppImage.")
	cmd.Flags().StringP(
		"version",
		"v",
		"",
		"Optional BrowserOS neo release tag/version (e.g. v0.54.0.7 or browserclaw/v0.54.0.7).",
	)
	return cmd
}

// ConfigBrowserOSNeoCmd registers the browseros-neo subcommand and its flags.
func ConfigBrowserOSNeoCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newBrowserOSNeoCmd())
}
