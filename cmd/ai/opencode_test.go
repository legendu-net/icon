package ai

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestConfigOpenCodeCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigOpenCodeCmd(root)

	cmd, _, err := root.Find([]string{"opencode"})
	if err != nil {
		t.Fatalf("expected opencode command to be registered: %v", err)
	}
	if cmd.Name() != "opencode" {
		t.Fatalf("expected command name opencode, got %q", cmd.Name())
	}
	if !slices.Contains(cmd.Aliases, "oc") {
		t.Fatalf("expected alias oc in %v", cmd.Aliases)
	}

	for _, flagName := range []string{"install", "uninstall", "config", "bin-dir", "container"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
}

func TestLinkOpenCodeBinary_CreatesParentAndSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, ".opencode", "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, ".local", "bin")
	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	dstBin := filepath.Join(binDir, "opencode")
	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_ReplacesExistingFile(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("new-binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	dstBin := filepath.Join(binDir, "opencode")
	if err := os.WriteFile(dstBin, []byte("stale-copy"), 0o600); err != nil {
		t.Fatalf("write stale copy: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_ReplacesStaleSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("new-binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	dstBin := filepath.Join(binDir, "opencode")
	if err := os.Symlink(filepath.Join(tmpDir, "missing", "old"), dstBin); err != nil {
		t.Fatalf("create stale symlink: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_MissingSource(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "does-not-exist")
	binDir := filepath.Join(tmpDir, "bin")

	if err := linkOpenCodeBinary(srcBin, binDir); err == nil {
		t.Fatalf("expected error when source binary does not exist")
	}
}

func TestLinkOpenCodeBinary_SourceIsDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src-dir")
	if err := os.MkdirAll(srcBin, 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, filepath.Join(tmpDir, "bin")); err == nil {
		t.Fatalf("expected error when source path is a directory")
	}
}

func TestLinkOpenCodeBinary_SelfLinkGuard(t *testing.T) {
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, ".opencode", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	srcBin := filepath.Join(binDir, "opencode")
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("expected self-link guard to succeed as no-op, got: %v", err)
	}

	info, err := os.Lstat(srcBin)
	if err != nil {
		t.Fatalf("expected srcBin to remain intact: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected srcBin to remain a regular file, not a symlink")
	}
}

func TestLinkOpenCodeBinary_DestinationIsDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	dstDir := filepath.Join(binDir, "opencode")
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatalf("mkdir dst dir: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err == nil {
		t.Fatalf("expected error when destination path is a directory")
	}
}

func TestUninstallOpenCode(t *testing.T) {
	tmpDir := t.TempDir()
	opencodeDir := filepath.Join(tmpDir, ".opencode")
	srcBin := filepath.Join(opencodeDir, "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, ".local", "bin")
	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	if err := uninstallOpenCode(opencodeDir, binDir); err != nil {
		t.Fatalf("uninstallOpenCode failed: %v", err)
	}

	if _, err := os.Lstat(filepath.Join(binDir, "opencode")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected symlink to be removed, got err=%v", err)
	}
	if _, err := os.Stat(opencodeDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected opencodeDir to be removed, got err=%v", err)
	}

	// Idempotent when already absent.
	if err := uninstallOpenCode(opencodeDir, binDir); err != nil {
		t.Fatalf("expected idempotent uninstallOpenCode, got: %v", err)
	}
}

func stubOpenCodeEnv(t *testing.T) {
	t.Helper()
	origRun := runSystemctlUser
	origStop := stopUnmanagedSvc
	origToolbx := detectInsideToolbx
	origAtomic := detectAtomicLinux
	origLinux := detectLinux
	t.Cleanup(func() {
		runSystemctlUser = origRun
		stopUnmanagedSvc = origStop
		detectInsideToolbx = origToolbx
		detectAtomicLinux = origAtomic
		detectLinux = origLinux
	})
}

func TestResolveOpenCodeContainer(t *testing.T) {
	stubOpenCodeEnv(t)

	detectInsideToolbx = func() bool { return true }
	detectAtomicLinux = func() bool { return false }
	got, err := resolveOpenCodeContainer("", false)
	if err != nil || got != defaultOpenCodeContainer {
		t.Fatalf("inside toolbx: got (%q, %v), want (%q, nil)", got, err, defaultOpenCodeContainer)
	}

	detectInsideToolbx = func() bool { return false }
	detectAtomicLinux = func() bool { return true }
	got, err = resolveOpenCodeContainer("", false)
	if err != nil || got != defaultOpenCodeContainer {
		t.Fatalf("atomic linux: got (%q, %v), want (%q, nil)", got, err, defaultOpenCodeContainer)
	}

	detectInsideToolbx = func() bool { return false }
	detectAtomicLinux = func() bool { return false }
	got, err = resolveOpenCodeContainer("", false)
	if err != nil || got != "" {
		t.Fatalf("native linux: got (%q, %v), want (\"\", nil)", got, err)
	}

	// Explicit overrides auto-detection.
	detectInsideToolbx = func() bool { return true }
	got, err = resolveOpenCodeContainer("", true)
	if err != nil || got != "" {
		t.Fatalf("explicit empty override: got (%q, %v), want (\"\", nil)", got, err)
	}
	got, err = resolveOpenCodeContainer("my-dev_box.1", true)
	if err != nil || got != "my-dev_box.1" {
		t.Fatalf("explicit container: got (%q, %v), want (\"my-dev_box.1\", nil)", got, err)
	}

	// Reject shell metacharacters.
	if _, err := resolveOpenCodeContainer("bad;rm -rf /", true); err == nil {
		t.Fatalf("expected error for invalid container name")
	}
}

func TestRenderOpenCodeServiceUnit_ToolbxAndNative(t *testing.T) {
	toolbxUnit, err := renderOpenCodeServiceUnit("/opt/bin", "agent")
	if err != nil {
		t.Fatalf("render toolbx unit: %v", err)
	}
	for _, want := range []string{
		"Description=OpenCode Service (toolbx: agent)",
		"ExecStart=/usr/bin/fish -c 'tbx_service start -b agent opencode /opt/bin/opencode serve --service'",
		"ExecStop=/usr/bin/fish -c 'tbx_service stop opencode /opt/bin/opencode service stop'",
		"WantedBy=default.target",
	} {
		if !strings.Contains(toolbxUnit, want) {
			t.Fatalf("toolbx unit missing %q:\n%s", want, toolbxUnit)
		}
	}

	nativeUnit, err := renderOpenCodeServiceUnit("/opt/bin", "")
	if err != nil {
		t.Fatalf("render native unit: %v", err)
	}
	for _, want := range []string{
		"Description=OpenCode Service\n",
		"ExecStart=/opt/bin/opencode serve --service",
		"ExecStop=/opt/bin/opencode service stop",
	} {
		if !strings.Contains(nativeUnit, want) {
			t.Fatalf("native unit missing %q:\n%s", want, nativeUnit)
		}
	}
	if strings.Contains(nativeUnit, "toolbox") || strings.Contains(nativeUnit, "tbx_service") {
		t.Fatalf("native unit should not reference toolbox or tbx_service:\n%s", nativeUnit)
	}
}

func TestInstallOpenCodeService(t *testing.T) {
	stubOpenCodeEnv(t)
	detectLinux = func() bool { return true }

	var calls []string
	runSystemctlUser = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(args) > 0 && args[0] == "is-active" {
			return nil, errors.New("inactive")
		}
		return nil, nil
	}
	stoppedUnmanaged := false
	stopUnmanagedSvc = func(_ string) {
		stoppedUnmanaged = true
	}

	unitPath := filepath.Join(t.TempDir(), "systemd", "user", openCodeServiceName)
	if err := installOpenCodeService(unitPath, "/opt/bin", "agent"); err != nil {
		t.Fatalf("installOpenCodeService failed: %v", err)
	}
	if _, err := os.Stat(unitPath); err != nil {
		t.Fatalf("expected unit file at %s: %v", unitPath, err)
	}
	if !stoppedUnmanaged {
		t.Fatalf("expected unmanaged opencode service to be stopped before systemd starts")
	}
	wantInstallCalls := []string{
		"daemon-reload",
		"is-active --quiet opencode.service",
		"enable opencode.service",
		"restart opencode.service",
	}
	if !slices.Equal(calls, wantInstallCalls) {
		t.Fatalf("install calls = %v, want %v", calls, wantInstallCalls)
	}
}

func TestRestartAndUninstallOpenCodeService(t *testing.T) {
	stubOpenCodeEnv(t)
	detectLinux = func() bool { return true }

	var calls []string
	runSystemctlUser = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	unitPath := filepath.Join(t.TempDir(), openCodeServiceName)
	if err := os.WriteFile(unitPath, []byte("[Unit]\n"), openCodeServiceFilePerm); err != nil {
		t.Fatalf("write unit file: %v", err)
	}

	if err := restartOpenCodeServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restartOpenCodeServiceIfInstalled failed: %v", err)
	}
	if !slices.Equal(calls, []string{"try-restart opencode.service"}) {
		t.Fatalf("restart calls = %v, want [try-restart opencode.service]", calls)
	}

	calls = nil
	if err := uninstallOpenCodeService(unitPath); err != nil {
		t.Fatalf("uninstallOpenCodeService failed: %v", err)
	}
	if _, err := os.Stat(unitPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unit file removed, got err=%v", err)
	}
	wantUninstallCalls := []string{
		"disable --now opencode.service",
		"daemon-reload",
	}
	if !slices.Equal(calls, wantUninstallCalls) {
		t.Fatalf("uninstall calls = %v, want %v", calls, wantUninstallCalls)
	}

	// Restart and uninstall are no-ops when unit is absent.
	calls = nil
	if err := restartOpenCodeServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restart when absent failed: %v", err)
	}
	if err := uninstallOpenCodeService(unitPath); err != nil {
		t.Fatalf("uninstall when absent failed: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected no systemctl calls when unit absent, got %v", calls)
	}
}

func TestOpenCodeService_SkipsOnNonLinux(t *testing.T) {
	stubOpenCodeEnv(t)
	detectLinux = func() bool { return false }
	runSystemctlUser = func(_ ...string) ([]byte, error) {
		t.Fatalf("systemctl should not be invoked on non-Linux")
		return nil, nil
	}

	unitPath := filepath.Join(t.TempDir(), openCodeServiceName)
	if err := installOpenCodeService(unitPath, "/opt/bin", ""); err != nil {
		t.Fatalf("install on non-Linux: %v", err)
	}
	if _, err := os.Stat(unitPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no unit file on non-Linux, got err=%v", err)
	}
	if err := restartOpenCodeServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restart on non-Linux: %v", err)
	}
	if err := uninstallOpenCodeService(unitPath); err != nil {
		t.Fatalf("uninstall on non-Linux: %v", err)
	}
}

func TestSystemdBinPathAndServicePath(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	got, err := systemdBinPath(filepath.Join(homeDir, ".local", "bin"))
	if err != nil || got != "%h/.local/bin/opencode" {
		t.Fatalf("home-relative systemdBinPath = (%q, %v), want (%%h/.local/bin/opencode, nil)", got, err)
	}

	for _, badDir := range []string{"/tmp/bad;dir", "/tmp/bad%dir", "/tmp/bad$dir", "/tmp/bad dir"} {
		if _, err := systemdBinPath(badDir); err == nil {
			t.Fatalf("expected error for unsafe binDir %q", badDir)
		}
	}

	customXDG := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", customXDG)
	wantCustom := filepath.Join(customXDG, "systemd", "user", openCodeServiceName)
	if gotPath := openCodeServicePath(); gotPath != wantCustom {
		t.Fatalf("openCodeServicePath with XDG = %q, want %q", gotPath, wantCustom)
	}

	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	wantDefault := filepath.Join(homeDir, ".config", "systemd", "user", openCodeServiceName)
	if gotPath := openCodeServicePath(); gotPath != wantDefault {
		t.Fatalf("openCodeServicePath relative XDG = %q, want %q", gotPath, wantDefault)
	}

	t.Setenv("XDG_CONFIG_HOME", "")
	if gotPath := openCodeServicePath(); gotPath != wantDefault {
		t.Fatalf("openCodeServicePath default = %q, want %q", gotPath, wantDefault)
	}
}

func TestOpenCodeService_EdgeCases(t *testing.T) {
	stubOpenCodeEnv(t)
	detectLinux = func() bool { return true }

	// Already active service skips stopUnmanagedSvc and replaces dangling symlink atomically.
	unitPath := filepath.Join(t.TempDir(), openCodeServiceName)
	if err := os.Symlink("/nonexistent/target", unitPath); err != nil {
		t.Fatalf("create dangling symlink: %v", err)
	}
	stoppedUnmanaged := false
	stopUnmanagedSvc = func(_ string) { stoppedUnmanaged = true }
	runSystemctlUser = func(_ ...string) ([]byte, error) { return nil, nil }

	if err := installOpenCodeService(unitPath, "/opt/bin", ""); err != nil {
		t.Fatalf("installOpenCodeService over dangling symlink: %v", err)
	}
	if stoppedUnmanaged {
		t.Fatalf("expected stopUnmanagedSvc to be skipped when unit is already active")
	}
	if info, err := os.Lstat(unitPath); err != nil || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected regular file after atomic write, got info=%v err=%v", info, err)
	}

	// Graceful fallback when systemctl is unavailable.
	runSystemctlUser = func(_ ...string) ([]byte, error) { return nil, errSystemctlUnavailable }
	if err := installOpenCodeService(unitPath, "/opt/bin", ""); err != nil {
		t.Fatalf("install with unavailable systemctl should succeed gracefully, got: %v", err)
	}
	if err := restartOpenCodeServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restart with unavailable systemctl should succeed gracefully, got: %v", err)
	}

	// Restart treats a dangling symlink as absent, while uninstall removes it via Lstat.
	danglingUnit := filepath.Join(t.TempDir(), openCodeServiceName)
	if err := os.Symlink("/nonexistent/target", danglingUnit); err != nil {
		t.Fatalf("create dangling symlink: %v", err)
	}
	var restartCalled bool
	runSystemctlUser = func(_ ...string) ([]byte, error) {
		restartCalled = true
		return nil, nil
	}
	if err := restartOpenCodeServiceIfInstalled(danglingUnit); err != nil {
		t.Fatalf("restart on dangling symlink: %v", err)
	}
	if restartCalled {
		t.Fatalf("expected restart to skip dangling symlink")
	}
	if err := uninstallOpenCodeService(danglingUnit); err != nil {
		t.Fatalf("uninstall dangling symlink: %v", err)
	}
	if _, err := os.Lstat(danglingUnit); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected dangling symlink to be removed, got err=%v", err)
	}
}
