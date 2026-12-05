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

func stubPaseoEnv(t *testing.T) {
	t.Helper()
	origRun := paseoRunSystemctl
	origStop := paseoStopUnmanaged
	origNPM := paseoRunNPM
	origTbx := paseoDetectInsideTbx
	origAtomic := paseoDetectAtomicLinux
	origLinux := paseoDetectLinux
	t.Cleanup(func() {
		paseoRunSystemctl = origRun
		paseoStopUnmanaged = origStop
		paseoRunNPM = origNPM
		paseoDetectInsideTbx = origTbx
		paseoDetectAtomicLinux = origAtomic
		paseoDetectLinux = origLinux
	})
}

func TestConfigPaseoCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigPaseoCmd(root)

	cmd, _, err := root.Find([]string{"paseo"})
	if err != nil {
		t.Fatalf("expected paseo command to be registered: %v", err)
	}
	if cmd.Name() != "paseo" {
		t.Fatalf("expected command name paseo, got %q", cmd.Name())
	}
	for _, flagName := range []string{"install", "uninstall", "config", "prefix", "container"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
}

func TestResolvePaseoContainer(t *testing.T) {
	stubPaseoEnv(t)

	paseoDetectInsideTbx = func() bool { return true }
	paseoDetectAtomicLinux = func() bool { return false }
	got, err := resolvePaseoContainer("", false)
	if err != nil || got != defaultPaseoContainer {
		t.Fatalf("inside toolbx: got (%q, %v), want (%q, nil)", got, err, defaultPaseoContainer)
	}

	paseoDetectInsideTbx = func() bool { return false }
	paseoDetectAtomicLinux = func() bool { return true }
	got, err = resolvePaseoContainer("", false)
	if err != nil || got != defaultPaseoContainer {
		t.Fatalf("atomic linux: got (%q, %v), want (%q, nil)", got, err, defaultPaseoContainer)
	}

	paseoDetectInsideTbx = func() bool { return false }
	paseoDetectAtomicLinux = func() bool { return false }
	got, err = resolvePaseoContainer("", false)
	if err != nil || got != "" {
		t.Fatalf("native linux: got (%q, %v), want (\"\", nil)", got, err)
	}

	paseoDetectInsideTbx = func() bool { return true }
	got, err = resolvePaseoContainer("", true)
	if err != nil || got != "" {
		t.Fatalf("explicit empty override: got (%q, %v), want (\"\", nil)", got, err)
	}
	got, err = resolvePaseoContainer("my-dev_box.1", true)
	if err != nil || got != "my-dev_box.1" {
		t.Fatalf("explicit container: got (%q, %v), want (\"my-dev_box.1\", nil)", got, err)
	}

	if _, err := resolvePaseoContainer("bad;rm -rf /", true); err == nil {
		t.Fatalf("expected error for invalid container name")
	}
}

func TestRenderPaseoServiceUnit_ToolbxAndNative(t *testing.T) {
	toolbxUnit, err := renderPaseoServiceUnit("/opt/paseo", "jupyterhub-ds")
	if err != nil {
		t.Fatalf("render toolbx unit: %v", err)
	}
	for _, want := range []string{
		"Description=Paseo Daemon (toolbx: jupyterhub-ds)",
		"tbx version jupyterhub-ds",
		"%t/paseo-container",
		"/usr/bin/toolbox run -c $c",
		"/opt/paseo/bin/paseo daemon run",
		"/opt/paseo/bin/paseo daemon stop",
		"WantedBy=default.target",
	} {
		if !strings.Contains(toolbxUnit, want) {
			t.Fatalf("toolbx unit missing %q:\n%s", want, toolbxUnit)
		}
	}

	nativeUnit, err := renderPaseoServiceUnit("/opt/paseo", "")
	if err != nil {
		t.Fatalf("render native unit: %v", err)
	}
	for _, want := range []string{
		"Description=Paseo Daemon\n",
		"ExecStart=/opt/paseo/bin/paseo daemon run",
		"ExecStop=/opt/paseo/bin/paseo daemon stop",
	} {
		if !strings.Contains(nativeUnit, want) {
			t.Fatalf("native unit missing %q:\n%s", want, nativeUnit)
		}
	}
	if strings.Contains(nativeUnit, "toolbox") {
		t.Fatalf("native unit should not reference toolbox:\n%s", nativeUnit)
	}
}

func TestInstallAndUninstallPaseoPackage(t *testing.T) {
	stubPaseoEnv(t)

	prefix := filepath.Join(t.TempDir(), "local[1]")
	bundledClaude := filepath.Join(
		prefix, "lib", "node_modules", "@getpaseo", "cli",
		"node_modules", "@anthropic-ai", "claude-agent-sdk-linux-x64", "claude",
	)
	keepFile := filepath.Join(filepath.Dir(bundledClaude), "package.json")

	var npmCalls [][]string
	paseoRunNPM = func(args ...string) error {
		npmCalls = append(npmCalls, slices.Clone(args))
		if len(args) > 0 && args[0] == "install" {
			if _, err := os.Stat(prefix); err != nil {
				t.Fatalf("expected prefix dir created before npm install: %v", err)
			}
			if err := os.MkdirAll(filepath.Dir(bundledClaude), 0o700); err != nil {
				t.Fatalf("mkdir bundled claude dir: %v", err)
			}
			if err := os.WriteFile(bundledClaude, []byte("fake-claude"), 0o600); err != nil {
				t.Fatalf("write bundled claude: %v", err)
			}
			if err := os.WriteFile(keepFile, []byte("{}"), 0o600); err != nil {
				t.Fatalf("write keepFile: %v", err)
			}
		}
		return nil
	}

	if err := installPaseoPackage(prefix); err != nil {
		t.Fatalf("installPaseoPackage failed: %v", err)
	}
	if _, err := os.Lstat(bundledClaude); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected bundled claude binary to be removed, got err=%v", err)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Fatalf("expected sibling package.json to remain intact, got err=%v", err)
	}
	if err := uninstallPaseoPackage(prefix); err != nil {
		t.Fatalf("uninstallPaseoPackage failed: %v", err)
	}

	want := [][]string{
		{"install", "-g", "--prefix", prefix, paseoNPMPackage},
		{"uninstall", "-g", "--prefix", prefix, paseoNPMPackage},
	}
	if len(npmCalls) != len(want) || !slices.Equal(npmCalls[0], want[0]) || !slices.Equal(npmCalls[1], want[1]) {
		t.Fatalf("npmCalls = %v, want %v", npmCalls, want)
	}
}

func TestInstallPaseoService(t *testing.T) {
	stubPaseoEnv(t)
	paseoDetectLinux = func() bool { return true }

	var calls []string
	paseoRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		if len(args) > 0 && args[0] == "is-active" {
			return nil, errors.New("inactive")
		}
		return nil, nil
	}
	stoppedUnmanaged := false
	paseoStopUnmanaged = func(_, _ string) { stoppedUnmanaged = true }

	unitPath := filepath.Join(t.TempDir(), "systemd", "user", paseoServiceName)
	if err := installPaseoService(unitPath, "/opt/paseo", "jupyterhub-ds"); err != nil {
		t.Fatalf("installPaseoService failed: %v", err)
	}
	if _, err := os.Stat(unitPath); err != nil {
		t.Fatalf("expected unit file at %s: %v", unitPath, err)
	}
	if !stoppedUnmanaged {
		t.Fatalf("expected unmanaged paseo daemon to be stopped before systemd starts")
	}
	wantCalls := []string{
		"daemon-reload",
		"is-active --quiet paseo.service",
		"enable paseo.service",
		"restart paseo.service",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("install calls = %v, want %v", calls, wantCalls)
	}
}

func TestRestartAndUninstallPaseoService(t *testing.T) {
	stubPaseoEnv(t)
	paseoDetectLinux = func() bool { return true }

	var calls []string
	paseoRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	unitPath := filepath.Join(t.TempDir(), paseoServiceName)
	if err := os.WriteFile(unitPath, []byte("[Unit]\n"), paseoServiceFilePerm); err != nil {
		t.Fatalf("write unit file: %v", err)
	}

	if err := restartPaseoServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restartPaseoServiceIfInstalled failed: %v", err)
	}
	if !slices.Equal(calls, []string{"try-restart paseo.service"}) {
		t.Fatalf("restart calls = %v, want [try-restart paseo.service]", calls)
	}

	calls = nil
	if err := uninstallPaseoService(unitPath); err != nil {
		t.Fatalf("uninstallPaseoService failed: %v", err)
	}
	if _, err := os.Stat(unitPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unit file removed, got err=%v", err)
	}
	wantUninstall := []string{"disable --now paseo.service", "daemon-reload"}
	if !slices.Equal(calls, wantUninstall) {
		t.Fatalf("uninstall calls = %v, want %v", calls, wantUninstall)
	}

	calls = nil
	if err := restartPaseoServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restart when absent failed: %v", err)
	}
	if err := uninstallPaseoService(unitPath); err != nil {
		t.Fatalf("uninstall when absent failed: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected no systemctl calls when unit absent, got %v", calls)
	}
}

func TestPaseoSystemdBinPathAndServicePath(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	got, err := paseoSystemdBinPath(filepath.Join(homeDir, ".local"))
	if err != nil || got != "%h/.local/bin/paseo" {
		t.Fatalf("home-relative paseoSystemdBinPath = (%q, %v), want (%%h/.local/bin/paseo, nil)", got, err)
	}

	for _, badPrefix := range []string{"", "   ", "/tmp/bad;dir", "/tmp/bad%dir", "/tmp/bad$dir", "/tmp/bad dir"} {
		if _, err := paseoSystemdBinPath(badPrefix); err == nil {
			t.Fatalf("expected error for unsafe prefix %q", badPrefix)
		}
	}
	if err := installPaseoPackage("   "); err == nil {
		t.Fatalf("expected error for whitespace prefix in installPaseoPackage")
	}
	if err := uninstallPaseoPackage(""); err == nil {
		t.Fatalf("expected error for empty prefix in uninstallPaseoPackage")
	}

	customXDG := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", customXDG)
	wantCustom := filepath.Join(customXDG, "systemd", "user", paseoServiceName)
	if gotPath := paseoServicePath(); gotPath != wantCustom {
		t.Fatalf("paseoServicePath with XDG = %q, want %q", gotPath, wantCustom)
	}

	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	wantDefault := filepath.Join(homeDir, ".config", "systemd", "user", paseoServiceName)
	if gotPath := paseoServicePath(); gotPath != wantDefault {
		t.Fatalf("paseoServicePath relative XDG = %q, want %q", gotPath, wantDefault)
	}
}

func TestPaseoService_EdgeCases(t *testing.T) {
	stubPaseoEnv(t)
	paseoDetectLinux = func() bool { return false }
	paseoRunSystemctl = func(_ ...string) ([]byte, error) {
		t.Fatalf("systemctl should not be invoked on non-Linux")
		return nil, nil
	}
	nonLinuxUnit := filepath.Join(t.TempDir(), paseoServiceName)
	if err := installPaseoService(nonLinuxUnit, "/opt/paseo", ""); err != nil {
		t.Fatalf("install on non-Linux: %v", err)
	}
	if err := restartPaseoServiceIfInstalled(nonLinuxUnit); err != nil {
		t.Fatalf("restart on non-Linux: %v", err)
	}
	if err := uninstallPaseoService(nonLinuxUnit); err != nil {
		t.Fatalf("uninstall on non-Linux: %v", err)
	}

	paseoDetectLinux = func() bool { return true }

	// Already active service skips stopUnmanaged and writes unit atomically.
	unitPath := filepath.Join(t.TempDir(), paseoServiceName)
	stoppedUnmanaged := false
	paseoStopUnmanaged = func(_, _ string) { stoppedUnmanaged = true }
	paseoRunSystemctl = func(_ ...string) ([]byte, error) { return nil, nil }
	if err := installPaseoService(unitPath, "/opt/paseo", ""); err != nil {
		t.Fatalf("installPaseoService when active: %v", err)
	}
	if stoppedUnmanaged {
		t.Fatalf("expected stopUnmanaged skipped when unit is already active")
	}

	// Graceful fallback when systemctl is unavailable on an existing regular unit file.
	paseoRunSystemctl = func(_ ...string) ([]byte, error) { return nil, errPaseoSystemctlUnavailable }
	if err := installPaseoService(unitPath, "/opt/paseo", ""); err != nil {
		t.Fatalf("install with unavailable systemctl: %v", err)
	}
	if err := restartPaseoServiceIfInstalled(unitPath); err != nil {
		t.Fatalf("restart with unavailable systemctl: %v", err)
	}

	// Restart skips dangling symlink; uninstall removes it via Lstat.
	danglingUnit := filepath.Join(t.TempDir(), paseoServiceName)
	if err := os.Symlink("/nonexistent/target", danglingUnit); err != nil {
		t.Fatalf("create dangling symlink: %v", err)
	}
	var restartCalled bool
	paseoRunSystemctl = func(_ ...string) ([]byte, error) {
		restartCalled = true
		return nil, nil
	}
	if err := restartPaseoServiceIfInstalled(danglingUnit); err != nil {
		t.Fatalf("restart on dangling symlink: %v", err)
	}
	if restartCalled {
		t.Fatalf("expected restart skipped on dangling symlink")
	}
	if err := uninstallPaseoService(danglingUnit); err != nil {
		t.Fatalf("uninstall dangling symlink: %v", err)
	}
	if _, err := os.Lstat(danglingUnit); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected dangling symlink removed, got err=%v", err)
	}
}

func TestRunPaseo_InstallVsInstallAndConfig(t *testing.T) {
	stubPaseoEnv(t)
	paseoDetectLinux = func() bool { return true }
	paseoDetectInsideTbx = func() bool { return false }
	paseoDetectAtomicLinux = func() bool { return false }
	paseoRunNPM = func(_ ...string) error { return nil }
	paseoStopUnmanaged = func(_, _ string) {}

	var calls []string
	paseoRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	tmpDir := t.TempDir()
	prefix := filepath.Join(tmpDir, "local")
	unitPath := filepath.Join(tmpDir, "systemd", "user", paseoServiceName)

	// -ic should not issue a duplicate try-restart before -c's enable + restart.
	if err := runPaseo(unitPath, prefix, "", false, true, true, false); err != nil {
		t.Fatalf("runPaseo -ic failed: %v", err)
	}
	wantIC := []string{
		"daemon-reload",
		"is-active --quiet paseo.service",
		"enable paseo.service",
		"restart paseo.service",
	}
	if !slices.Equal(calls, wantIC) {
		t.Fatalf("-ic systemctl calls = %v, want %v", calls, wantIC)
	}

	// -i alone should issue try-restart when unit exists.
	calls = nil
	if err := runPaseo(unitPath, prefix, "", false, true, false, false); err != nil {
		t.Fatalf("runPaseo -i failed: %v", err)
	}
	if !slices.Equal(calls, []string{"try-restart paseo.service"}) {
		t.Fatalf("-i systemctl calls = %v, want [try-restart paseo.service]", calls)
	}
}
