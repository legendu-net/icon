package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const (
	testBrowserOSNeoTag      = "browserclaw/v0.54.0.7"
	testBrowserOSNeoX64Asset = "BrowserOS_neo_v0.54.0.7_x64.AppImage"
	testBrowserOSNeoArch     = "amd64"
)

func stubBrowserOSNeoEnv(t *testing.T) {
	t.Helper()
	origIsLinux := browserOSNeoIsLinux
	origArch := browserOSNeoArch
	origHTTPGet := browserOSNeoHTTPGet
	origDownload := browserOSNeoDownloadFile
	origRemove := browserOSNeoRemove
	t.Cleanup(func() {
		browserOSNeoIsLinux = origIsLinux
		browserOSNeoArch = origArch
		browserOSNeoHTTPGet = origHTTPGet
		browserOSNeoDownloadFile = origDownload
		browserOSNeoRemove = origRemove
	})
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return data
}

func TestConfigBrowserOSNeoCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigBrowserOSNeoCmd(root)

	cmd, _, err := root.Find([]string{"browseros-neo"})
	if err != nil {
		t.Fatalf("expected browseros-neo command to be registered: %v", err)
	}
	if cmd.Name() != "browseros-neo" {
		t.Fatalf("expected command name browseros-neo, got %q", cmd.Name())
	}
	for _, alias := range []string{"browseros_neo", "browserosneo", "neo"} {
		if !slices.Contains(cmd.Aliases, alias) {
			t.Fatalf("expected alias %q in %v", alias, cmd.Aliases)
		}
	}
	for _, flagName := range []string{"install", "uninstall", "config", "app-dir", "version"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
	if got := cmd.Flags().Lookup("app-dir").DefValue; got != defaultBrowserOSNeoAppDir {
		t.Fatalf("default app-dir = %q, want %q", got, defaultBrowserOSNeoAppDir)
	}
	if got := cmd.Flags().Lookup("version").DefValue; got != "" {
		t.Fatalf("default version = %q, want empty string", got)
	}
}

func TestResolveBrowserOSNeoAsset_FiltersAndArchMatch(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	releases := []browserOSNeoRelease{
		{
			TagName: "ext-bugreporter/v58.0.0.2",
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v58.0.0.2_x64.AppImage", BrowserDownloadURL: "https://example.com/ext.AppImage"},
			},
		},
		{
			TagName: "ext-browserclaw/v1.0.0",
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v1.0.0_x64.AppImage", BrowserDownloadURL: "https://example.com/ext-bc.AppImage"},
			},
		},
		{
			TagName: "claw-server/v1.0.0",
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v1.0.0_x64.AppImage", BrowserDownloadURL: "https://example.com/cs.AppImage"},
			},
		},
		{
			TagName: "browserclaw/v0.55.0.0",
			Draft:   true,
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v0.55.0.0_x64.AppImage", BrowserDownloadURL: "https://example.com/draft.AppImage"},
			},
		},
		{
			TagName:    "browserclaw/v0.54.1.0",
			Prerelease: true,
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v0.54.1.0_x64.AppImage", BrowserDownloadURL: "https://example.com/pre.AppImage"},
			},
		},
		{
			TagName: "browserclaw/v0.51.2.4",
			Assets: []browserOSNeoAsset{
				{Name: "BrowserOS_neo_v0.51.2.4_x64.exe", BrowserDownloadURL: "https://example.com/win.exe"},
			},
		},
		{
			TagName: "browserclaw/v0.54.0.7",
			Assets: []browserOSNeoAsset{
				{
					Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage.zsync",
					BrowserDownloadURL: "https://example.com/x64.zsync",
				},
				{
					Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage",
					BrowserDownloadURL: "https://example.com/x64.AppImage",
				},
				{
					Name:               "BrowserOS_neo_v0.54.0.7_arm64.AppImage",
					BrowserDownloadURL: "https://example.com/arm64.AppImage",
				},
			},
		},
	}
	payload := mustMarshalJSON(t, releases)
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) { return payload, nil }

	tag, asset, err := resolveBrowserOSNeoAsset("", "amd64")
	if err != nil {
		t.Fatalf("resolveBrowserOSNeoAsset(amd64) failed: %v", err)
	}
	if tag != testBrowserOSNeoTag || asset.Name != testBrowserOSNeoX64Asset {
		t.Fatalf("got (%q, %q), want (%s, %s)", tag, asset.Name, testBrowserOSNeoTag, testBrowserOSNeoX64Asset)
	}

	tag, asset, err = resolveBrowserOSNeoAsset("", "arm64")
	if err != nil {
		t.Fatalf("resolveBrowserOSNeoAsset(arm64) failed: %v", err)
	}
	if tag != testBrowserOSNeoTag || asset.Name != "BrowserOS_neo_v0.54.0.7_arm64.AppImage" {
		t.Fatalf("got (%q, %q), want (%s, BrowserOS_neo_v0.54.0.7_arm64.AppImage)", tag, asset.Name, testBrowserOSNeoTag)
	}
}

func TestResolveBrowserOSNeoAsset_Pagination(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	page1 := make([]browserOSNeoRelease, browserOSNeoReleasesPerPage)
	for i := range page1 {
		page1[i] = browserOSNeoRelease{TagName: fmt.Sprintf("ext-bugreporter/v%d.0.0", i)}
	}
	page2 := []browserOSNeoRelease{
		{
			TagName: "browserclaw/v0.54.0.7",
			Assets: []browserOSNeoAsset{
				{
					Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage",
					BrowserDownloadURL: "https://example.com/v0.54.0.7_x64.AppImage",
				},
			},
		},
	}

	var requestedURLs []string
	browserOSNeoHTTPGet = func(url string) ([]byte, error) {
		requestedURLs = append(requestedURLs, url)
		if strings.Contains(url, "&page=1") {
			return mustMarshalJSON(t, page1), nil
		}
		if strings.Contains(url, "&page=2") {
			return mustMarshalJSON(t, page2), nil
		}
		return nil, fmt.Errorf("unexpected URL: %s", url)
	}

	tag, asset, err := resolveBrowserOSNeoAsset("", "amd64")
	if err != nil {
		t.Fatalf("resolveBrowserOSNeoAsset pagination failed: %v", err)
	}
	if tag != testBrowserOSNeoTag || asset.Name != testBrowserOSNeoX64Asset {
		t.Fatalf("unexpected result: (%q, %q)", tag, asset.Name)
	}
	if len(requestedURLs) != 2 {
		t.Fatalf("expected 2 page requests, got %d: %v", len(requestedURLs), requestedURLs)
	}
}

func TestResolveBrowserOSNeoAsset_ExplicitVersion(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	rel := browserOSNeoRelease{
		TagName: "browserclaw/v0.54.0.7",
		Assets: []browserOSNeoAsset{
			{
				Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage",
				BrowserDownloadURL: "https://example.com/v0.54.0.7_x64.AppImage",
			},
		},
	}
	payload := mustMarshalJSON(t, rel)
	wantURL := "https://api.github.com/repos/browseros-ai/BrowserOS/releases/tags/browserclaw/v0.54.0.7"

	for _, ver := range []string{"v0.54.0.7", "browserclaw/v0.54.0.7"} {
		var gotURL string
		browserOSNeoHTTPGet = func(url string) ([]byte, error) {
			gotURL = url
			return payload, nil
		}
		tag, asset, err := resolveBrowserOSNeoAsset(ver, "amd64")
		if err != nil {
			t.Fatalf("resolveBrowserOSNeoAsset(%q) failed: %v", ver, err)
		}
		if gotURL != wantURL {
			t.Fatalf("URL for %q = %q, want %q", ver, gotURL, wantURL)
		}
		if tag != testBrowserOSNeoTag || asset.Name != testBrowserOSNeoX64Asset {
			t.Fatalf("unexpected result for %q: (%q, %q)", ver, tag, asset.Name)
		}
	}
}

func TestResolveBrowserOSNeoAsset_Errors(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	if _, _, err := resolveBrowserOSNeoAsset("", "riscv64"); err == nil {
		t.Fatalf("expected error for unsupported architecture")
	}

	// Missing asset in explicit version.
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) {
		return mustMarshalJSON(t, browserOSNeoRelease{TagName: "browserclaw/v0.51.2.4"}), nil
	}
	if _, _, err := resolveBrowserOSNeoAsset("v0.51.2.4", "amd64"); err == nil {
		t.Fatalf("expected error when explicit release has no matching AppImage")
	}

	// No matching release in list.
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) {
		return mustMarshalJSON(t, []browserOSNeoRelease{}), nil
	}
	if _, _, err := resolveBrowserOSNeoAsset("", "amd64"); err == nil {
		t.Fatalf("expected error when no release matches")
	}
}

func TestInstallBrowserOSNeo(t *testing.T) {
	stubBrowserOSNeoEnv(t)
	browserOSNeoIsLinux = func() bool { return true }
	browserOSNeoArch = func() string { return testBrowserOSNeoArch }
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) {
		return mustMarshalJSON(t, []browserOSNeoRelease{
			{
				TagName: "browserclaw/v0.54.0.7",
				Assets: []browserOSNeoAsset{
					{
						Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage",
						BrowserDownloadURL: "https://example.com/v0.54.0.7_x64.AppImage",
					},
				},
			},
		}), nil
	}
	const wantContent = "\x7fELFfake-appimage-content"
	browserOSNeoDownloadFile = func(_, dst string) error {
		return os.WriteFile(dst, []byte(wantContent), 0o600)
	}

	appDir := filepath.Join(t.TempDir(), "Applications")
	if err := installBrowserOSNeo(appDir, ""); err != nil {
		t.Fatalf("installBrowserOSNeo failed: %v", err)
	}

	dstPath := filepath.Join(appDir, browserOSNeoAppImageName)
	data, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("reading installed AppImage: %v", err)
	}
	if string(data) != wantContent {
		t.Fatalf("installed content = %q, want %q", string(data), wantContent)
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		t.Fatalf("stat installed AppImage: %v", err)
	}
	if info.Mode().Perm() != browserOSNeoExecPerm {
		t.Fatalf("installed permissions = %o, want %o", info.Mode().Perm(), browserOSNeoExecPerm)
	}
	entries, err := os.ReadDir(appDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", appDir, err)
	}
	if len(entries) != 1 || entries[0].Name() != browserOSNeoAppImageName {
		t.Fatalf("expected only %s in %s, got %v", browserOSNeoAppImageName, appDir, entries)
	}
}

func TestInstallBrowserOSNeo_ErrorsAndCleanup(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	// Non-Linux rejected.
	browserOSNeoIsLinux = func() bool { return false }
	if err := installBrowserOSNeo(t.TempDir(), ""); err == nil {
		t.Fatalf("expected error on non-Linux")
	}

	// Empty app-dir rejected.
	browserOSNeoIsLinux = func() bool { return true }
	if err := installBrowserOSNeo("   ", ""); err == nil {
		t.Fatalf("expected error for empty app-dir")
	}

	// Failed download cleans up temp file.
	browserOSNeoArch = func() string { return testBrowserOSNeoArch }
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) {
		return mustMarshalJSON(t, []browserOSNeoRelease{
			{
				TagName: "browserclaw/v0.54.0.7",
				Assets: []browserOSNeoAsset{
					{
						Name:               "BrowserOS_neo_v0.54.0.7_x64.AppImage",
						BrowserDownloadURL: "https://example.com/v0.54.0.7_x64.AppImage",
					},
				},
			},
		}), nil
	}
	browserOSNeoDownloadFile = func(_, _ string) error {
		return errors.New("network error")
	}

	appDir := filepath.Join(t.TempDir(), "Applications")
	if err := installBrowserOSNeo(appDir, ""); err == nil {
		t.Fatalf("expected error when download fails")
	}
	entries, err := os.ReadDir(appDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", appDir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected temp files cleaned up, got %v", entries)
	}
}

func TestInstallBrowserOSNeo_RejectsNonELFAndPreservesExisting(t *testing.T) {
	stubBrowserOSNeoEnv(t)
	browserOSNeoIsLinux = func() bool { return true }
	browserOSNeoArch = func() string { return testBrowserOSNeoArch }
	browserOSNeoHTTPGet = func(_ string) ([]byte, error) {
		return mustMarshalJSON(t, []browserOSNeoRelease{
			{
				TagName: testBrowserOSNeoTag,
				Assets: []browserOSNeoAsset{
					{
						Name:               testBrowserOSNeoX64Asset,
						BrowserDownloadURL: "https://example.com/v0.54.0.7_x64.AppImage",
					},
				},
			},
		}), nil
	}
	browserOSNeoDownloadFile = func(_, dst string) error {
		return os.WriteFile(dst, []byte("<html>404 Not Found</html>"), 0o600)
	}

	appDir := filepath.Join(t.TempDir(), "Applications")
	if err := os.MkdirAll(appDir, browserOSNeoDirPerm); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	dstPath := filepath.Join(appDir, browserOSNeoAppImageName)
	const existingContent = "\x7fELFexisting-good-binary"
	if err := os.WriteFile(dstPath, []byte(existingContent), 0o600); err != nil {
		t.Fatalf("WriteFile existing: %v", err)
	}

	if err := installBrowserOSNeo(appDir, ""); err == nil {
		t.Fatalf("expected error for non-ELF download")
	}

	got, err := os.ReadFile(dstPath)
	if err != nil {
		t.Fatalf("ReadFile existing: %v", err)
	}
	if string(got) != existingContent {
		t.Fatalf("existing file modified: got %q, want %q", string(got), existingContent)
	}
	entries, err := os.ReadDir(appDir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", appDir, err)
	}
	if len(entries) != 1 || entries[0].Name() != browserOSNeoAppImageName {
		t.Fatalf("expected only %s in %s, got %v", browserOSNeoAppImageName, appDir, entries)
	}
}

func TestDefaultBrowserOSNeoDownloadFile_RejectsNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "out.AppImage")
	if err := defaultBrowserOSNeoDownloadFile(srv.URL, dst); err == nil {
		t.Fatalf("expected error for HTTP 404 response")
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no destination file created on HTTP error, got err=%v", err)
	}
}

func TestRunBrowserOSNeoAndUninstall(t *testing.T) {
	stubBrowserOSNeoEnv(t)

	// Non-Linux uninstall rejected.
	browserOSNeoIsLinux = func() bool { return false }
	if err := uninstallBrowserOSNeo(t.TempDir()); err == nil {
		t.Fatalf("expected error on non-Linux uninstall")
	}

	// Config returns nil cleanly.
	if err := runBrowserOSNeo("", "", false, true, false); err != nil {
		t.Fatalf("runBrowserOSNeo(--config) failed: %v", err)
	}

	browserOSNeoIsLinux = func() bool { return true }
	var removed string
	browserOSNeoRemove = func(path string) { removed = path }

	appDir := filepath.Join(t.TempDir(), "Applications")
	if err := uninstallBrowserOSNeo(appDir); err != nil {
		t.Fatalf("uninstallBrowserOSNeo failed: %v", err)
	}
	want := filepath.Join(appDir, browserOSNeoAppImageName)
	if removed != want {
		t.Fatalf("RemoveAll(%q), want %q", removed, want)
	}
}
