package dev

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func stubReposcanEnv(t *testing.T) {
	t.Helper()
	origDownload := reposcanDownload
	origFetch := reposcanFetchData
	origRun := reposcanRunCmd
	origRemove := reposcanRemove
	origMkdir := reposcanMkdirAll
	origBackup := reposcanBackupOrRemove
	origCopy := reposcanCopyOrSymlink
	t.Cleanup(func() {
		reposcanDownload = origDownload
		reposcanFetchData = origFetch
		reposcanRunCmd = origRun
		reposcanRemove = origRemove
		reposcanMkdirAll = origMkdir
		reposcanBackupOrRemove = origBackup
		reposcanCopyOrSymlink = origCopy
	})
}

func TestConfigReposcanCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigReposcanCmd(root)

	cmd, _, err := root.Find([]string{reposcanBinaryName})
	if err != nil {
		t.Fatalf("expected reposcan command to be registered: %v", err)
	}
	if cmd.Name() != reposcanBinaryName {
		t.Fatalf("expected command name %q, got %q", reposcanBinaryName, cmd.Name())
	}
	for _, flagName := range []string{"install", "uninstall", "config", "yes", "sudo", "no-backup", "copy", "bin-dir"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
	binDirFlag := cmd.Flags().Lookup("bin-dir")
	if binDirFlag.DefValue != defaultReposcanBinDir {
		t.Fatalf("expected default bin-dir %q, got %q", defaultReposcanBinDir, binDirFlag.DefValue)
	}
}

func TestInstallReposcan(t *testing.T) {
	stubReposcanEnv(t)

	var gotRepo, gotVer, gotOutput string
	var gotKeywords map[string][]string
	var gotExclude []string
	reposcanDownload = func(repo, ver string, keywords map[string][]string, keywordsExclude []string, output string) {
		gotRepo = repo
		gotVer = ver
		gotKeywords = keywords
		gotExclude = keywordsExclude
		gotOutput = output
	}

	var commands []string
	reposcanRunCmd = func(cmd string, _ ...string) {
		commands = append(commands, cmd)
	}

	binDir := t.TempDir()
	installReposcan(binDir, false)

	if gotRepo != reposcanGitHubRepo {
		t.Fatalf("expected repo %q, got %q", reposcanGitHubRepo, gotRepo)
	}
	if gotVer != "" {
		t.Fatalf("expected empty version (latest), got %q", gotVer)
	}
	wantExclude := []string{".sha256", ".tar.gz", ".zip"}
	if !slices.Equal(gotExclude, wantExclude) {
		t.Fatalf("expected exclude slice %v, got %v", wantExclude, gotExclude)
	}
	for _, key := range []string{"amd64", "arm64", "linux", "darwin"} {
		if !slices.Equal(gotKeywords[key], []string{key}) {
			t.Fatalf("expected keywords[%q] = [%q], got %v", key, key, gotKeywords[key])
		}
	}
	if filepath.Base(gotOutput) != reposcanBinaryName {
		t.Fatalf("expected downloaded file basename %q, got %q", reposcanBinaryName, gotOutput)
	}
	if len(commands) != 1 {
		t.Fatalf("expected 1 command, got %d: %v", len(commands), commands)
	}
	wantDst := filepath.Join(binDir, reposcanBinaryName)
	if !strings.Contains(commands[0], "install -m 755 "+gotOutput+" "+wantDst) {
		t.Fatalf("unexpected install command: %q", commands[0])
	}
	if strings.Contains(commands[0], "sudo") {
		t.Fatalf("did not expect sudo for writable temp binDir: %q", commands[0])
	}

	if os.Geteuid() != 0 {
		commands = nil
		installReposcan(binDir, true)
		if len(commands) != 1 || !strings.Contains(commands[0], "sudo ") {
			t.Fatalf("expected sudo when forceSudo=true, got %v", commands)
		}
	}
}

func TestConfigReposcanDir_EntryByEntry(t *testing.T) {
	stubReposcanEnv(t)

	src := t.TempDir()
	dst := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "config.toml"), []byte("theme = 'dark'\n"), 0o600); err != nil {
		t.Fatalf("WriteFile src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "telemetry.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatalf("WriteFile dst: %v", err)
	}

	var mkdirCalls []string
	reposcanMkdirAll = func(path, perm string) {
		mkdirCalls = append(mkdirCalls, path+":"+perm)
	}
	var backupCalls []string
	var backupFlags []bool
	reposcanBackupOrRemove = func(path string, backup bool) {
		backupCalls = append(backupCalls, path)
		backupFlags = append(backupFlags, backup)
	}
	var copyCalls [][2]string
	var copyFlags []bool
	reposcanCopyOrSymlink = func(s, d string, doCopy bool) {
		copyCalls = append(copyCalls, [2]string{s, d})
		copyFlags = append(copyFlags, doCopy)
	}

	configReposcanDir(src, dst, true, false)

	if !slices.Equal(mkdirCalls, []string{dst + ":"}) {
		t.Fatalf("unexpected MkdirAll calls: %v", mkdirCalls)
	}
	wantSrcEntry := filepath.Join(src, "config.toml")
	wantDstEntry := filepath.Join(dst, "config.toml")
	if !slices.Equal(backupCalls, []string{wantDstEntry}) || !slices.Equal(backupFlags, []bool{true}) {
		t.Fatalf("unexpected BackupOrRemove calls: %v, %v", backupCalls, backupFlags)
	}
	if len(copyCalls) != 1 || copyCalls[0] != [2]string{wantSrcEntry, wantDstEntry} || !slices.Equal(copyFlags, []bool{false}) {
		t.Fatalf("unexpected CopyOrSymlink calls: %v, %v", copyCalls, copyFlags)
	}
	if _, err := os.Stat(filepath.Join(dst, "telemetry.json")); err != nil {
		t.Fatalf("expected machine-local telemetry.json to remain untouched: %v", err)
	}

	backupCalls, backupFlags = nil, nil
	copyCalls, copyFlags = nil, nil
	configReposcanDir(src, dst, false, true)
	if !slices.Equal(backupFlags, []bool{false}) || !slices.Equal(copyFlags, []bool{true}) {
		t.Fatalf("expected backup=false, doCopy=true; got %v, %v", backupFlags, copyFlags)
	}
}

func TestUninstallReposcan(t *testing.T) {
	stubReposcanEnv(t)

	var removed string
	reposcanRemove = func(path string) { removed = path }

	binDir := t.TempDir()
	uninstallReposcan(binDir)

	want := filepath.Join(binDir, reposcanBinaryName)
	if removed != want {
		t.Fatalf("RemoveAll(%q), want %q", removed, want)
	}
}
