package virtualization

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func stubTbxEnv(t *testing.T) {
	t.Helper()
	origRun := tbxRunSystemctl
	origInside := tbxDetectInsideTbx
	origLinux := tbxDetectLinux
	t.Cleanup(func() {
		tbxRunSystemctl = origRun
		tbxDetectInsideTbx = origInside
		tbxDetectLinux = origLinux
	})
}

func TestConfigTbxCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigTbxCmd(root)

	cmd, _, err := root.Find([]string{"tbx"})
	if err != nil {
		t.Fatalf("expected tbx command to be registered: %v", err)
	}
	if cmd.Name() != "tbx" {
		t.Fatalf("expected command name tbx, got %q", cmd.Name())
	}

	for _, tc := range []struct {
		name      string
		shorthand string
		defValue  string
	}{
		{name: "config", shorthand: "c", defValue: "false"},
		{name: "uninstall", shorthand: "u", defValue: "false"},
		{name: "base", shorthand: "b", defValue: defaultTbxBase},
	} {
		flag := cmd.Flags().Lookup(tc.name)
		if flag == nil {
			t.Fatalf("expected flag %q to be registered", tc.name)
		}
		if flag.Shorthand != tc.shorthand {
			t.Fatalf("flag %q shorthand = %q, want %q", tc.name, flag.Shorthand, tc.shorthand)
		}
		if flag.DefValue != tc.defValue {
			t.Fatalf("flag %q default = %q, want %q", tc.name, flag.DefValue, tc.defValue)
		}
	}
}

func TestValidateTbxBase(t *testing.T) {
	valid := []string{"agent", "dev-1", "my_box.2", "A0"}
	for _, base := range valid {
		if err := validateTbxBase(base); err != nil {
			t.Errorf("validateTbxBase(%q) returned unexpected error: %v", base, err)
		}
	}

	invalid := []string{
		"",
		"-agent",
		".agent",
		"_agent",
		"agent;rm -rf /",
		"agent' && id",
		"agent $(whoami)",
		"agent name",
		"agent/sub",
		"agent\nExecStart=/bin/sh",
	}
	for _, base := range invalid {
		if err := validateTbxBase(base); err == nil {
			t.Errorf("validateTbxBase(%q) expected error, got nil", base)
		}
	}
}

func TestRenderTbxUpdateUnits(t *testing.T) {
	service, err := renderTbxUpdateServiceUnit("agent")
	if err != nil {
		t.Fatalf("renderTbxUpdateServiceUnit failed: %v", err)
	}
	wantService := `[Unit]
Description=Pull latest agent toolbox image and create new container if updated
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/fish -c 'tbx new agent'
`
	if service != wantService {
		t.Fatalf("service unit mismatch:\ngot:\n%s\nwant:\n%s", service, wantService)
	}

	timer, err := renderTbxUpdateTimerUnit("dev_box.1")
	if err != nil {
		t.Fatalf("renderTbxUpdateTimerUnit failed: %v", err)
	}
	wantTimer := `[Unit]
Description=Daily update of dev_box.1 toolbox image and container

[Timer]
OnCalendar=daily
RandomizedDelaySec=15m
Persistent=true

[Install]
WantedBy=timers.target
`
	if timer != wantTimer {
		t.Fatalf("timer unit mismatch:\ngot:\n%s\nwant:\n%s", timer, wantTimer)
	}

	if _, err := renderTbxUpdateServiceUnit("bad;id"); err == nil {
		t.Fatalf("expected error rendering service unit with invalid base")
	}
	if _, err := renderTbxUpdateTimerUnit("bad;id"); err == nil {
		t.Fatalf("expected error rendering timer unit with invalid base")
	}
}

func TestTbxSystemdUserDir(t *testing.T) {
	customDir := filepath.Join(t.TempDir(), "xdg-config")
	t.Setenv("XDG_CONFIG_HOME", customDir)
	if got, want := tbxSystemdUserDir(), filepath.Join(customDir, "systemd", "user"); got != want {
		t.Fatalf("tbxSystemdUserDir() with absolute XDG_CONFIG_HOME = %q, want %q", got, want)
	}

	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	got := tbxSystemdUserDir()
	wantSuffix := filepath.Join(".config", "systemd", "user")
	if !strings.HasSuffix(got, wantSuffix) {
		t.Fatalf("tbxSystemdUserDir() with relative XDG_CONFIG_HOME = %q, want suffix %q", got, wantSuffix)
	}
}

func TestInstallTbxUpdateUnits_Success(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }

	var calls []string
	tbxRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := installTbxUpdateUnits(unitDir, "mybox"); err != nil {
		t.Fatalf("installTbxUpdateUnits failed: %v", err)
	}

	serviceData, err := os.ReadFile(filepath.Join(unitDir, tbxUpdateServiceName))
	if err != nil {
		t.Fatalf("reading service unit: %v", err)
	}
	if !strings.Contains(string(serviceData), "ExecStart=/usr/bin/fish -c 'tbx new mybox'") {
		t.Fatalf("unexpected service unit content:\n%s", string(serviceData))
	}

	timerData, err := os.ReadFile(filepath.Join(unitDir, tbxUpdateTimerName))
	if err != nil {
		t.Fatalf("reading timer unit: %v", err)
	}
	if !strings.Contains(string(timerData), "Description=Daily update of mybox toolbox image and container") {
		t.Fatalf("unexpected timer unit content:\n%s", string(timerData))
	}

	wantCalls := []string{
		"daemon-reload",
		"enable --now tbx-update.timer",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", calls, wantCalls)
	}
}

func TestInstallTbxUpdateUnits_SystemctlUnavailable(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }
	tbxRunSystemctl = func(_ ...string) ([]byte, error) {
		return nil, errTbxSystemctlUnavailable
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := installTbxUpdateUnits(unitDir, defaultTbxBase); err != nil {
		t.Fatalf("expected warning-only success when systemctl is unavailable, got: %v", err)
	}

	for _, name := range []string{tbxUpdateServiceName, tbxUpdateTimerName} {
		if _, err := os.Stat(filepath.Join(unitDir, name)); err != nil {
			t.Fatalf("expected %s to be written even when systemctl is unavailable: %v", name, err)
		}
	}
}

func TestInstallTbxUpdateUnits_SystemctlError(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }
	tbxRunSystemctl = func(args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "enable" {
			return []byte("unit error"), errors.New("exit status 1")
		}
		return nil, nil
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	err := installTbxUpdateUnits(unitDir, defaultTbxBase)
	if err == nil || !strings.Contains(err.Error(), "enable --now tbx-update.timer") {
		t.Fatalf("expected enable error, got: %v", err)
	}
}

func TestInstallTbxUpdateUnits_SkipsNonLinux(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return false }

	called := false
	tbxRunSystemctl = func(_ ...string) ([]byte, error) {
		called = true
		return nil, nil
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := installTbxUpdateUnits(unitDir, defaultTbxBase); err != nil {
		t.Fatalf("installTbxUpdateUnits on non-Linux failed: %v", err)
	}
	if called {
		t.Fatalf("expected systemctl not to be called on non-Linux")
	}
	if _, err := os.Stat(unitDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected unitDir not to be created on non-Linux, got err=%v", err)
	}
}

func TestUninstallTbxUpdateUnits(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o750); err != nil {
		t.Fatalf("mkdir unitDir: %v", err)
	}
	servicePath := filepath.Join(unitDir, tbxUpdateServiceName)
	timerPath := filepath.Join(unitDir, tbxUpdateTimerName)
	if err := os.WriteFile(servicePath, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write service file: %v", err)
	}
	if err := os.WriteFile(timerPath, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write timer file: %v", err)
	}

	var calls []string
	tbxRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	if err := uninstallTbxUpdateUnits(unitDir); err != nil {
		t.Fatalf("uninstallTbxUpdateUnits failed: %v", err)
	}
	for _, p := range []string{servicePath, timerPath} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be removed, got err=%v", p, err)
		}
	}
	wantCalls := []string{
		"disable --now tbx-update.timer",
		"daemon-reload",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", calls, wantCalls)
	}
}

func TestUninstallTbxUpdateUnits_PartialAndMissing(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }

	var calls []string
	tbxRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	// Neither file exists -> no-op.
	if err := uninstallTbxUpdateUnits(unitDir); err != nil {
		t.Fatalf("uninstall with no unit files failed: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected no systemctl calls when no unit files exist, got %v", calls)
	}

	// Only service file exists -> still cleans up and runs daemon-reload.
	if err := os.MkdirAll(unitDir, 0o750); err != nil {
		t.Fatalf("mkdir unitDir: %v", err)
	}
	servicePath := filepath.Join(unitDir, tbxUpdateServiceName)
	if err := os.WriteFile(servicePath, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write service file: %v", err)
	}
	if err := uninstallTbxUpdateUnits(unitDir); err != nil {
		t.Fatalf("uninstall with partial unit files failed: %v", err)
	}
	if _, err := os.Lstat(servicePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be removed, got err=%v", servicePath, err)
	}
	wantCalls := []string{
		"disable --now tbx-update.timer",
		"daemon-reload",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", calls, wantCalls)
	}
}

func TestUninstallTbxUpdateUnits_SkipsNonLinux(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return false }

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o750); err != nil {
		t.Fatalf("mkdir unitDir: %v", err)
	}
	timerPath := filepath.Join(unitDir, tbxUpdateTimerName)
	if err := os.WriteFile(timerPath, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatalf("write timer file: %v", err)
	}

	called := false
	tbxRunSystemctl = func(_ ...string) ([]byte, error) {
		called = true
		return nil, nil
	}

	if err := uninstallTbxUpdateUnits(unitDir); err != nil {
		t.Fatalf("uninstall on non-Linux failed: %v", err)
	}
	if called {
		t.Fatalf("expected systemctl not to be called on non-Linux")
	}
	if _, err := os.Stat(timerPath); err != nil {
		t.Fatalf("expected existing file untouched on non-Linux: %v", err)
	}
}

func TestRunTbx(t *testing.T) {
	stubTbxEnv(t)
	tbxDetectLinux = func() bool { return true }

	var calls []string
	tbxRunSystemctl = func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}

	unitDir := filepath.Join(t.TempDir(), "systemd", "user")
	if err := runTbx(tbxOptions{
		unitDir:   unitDir,
		base:      "agent",
		config:    true,
		uninstall: true,
	}); err != nil {
		t.Fatalf("runTbx failed: %v", err)
	}

	wantCalls := []string{
		"daemon-reload",
		"enable --now tbx-update.timer",
		"disable --now tbx-update.timer",
		"daemon-reload",
	}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("systemctl calls = %v, want %v", calls, wantCalls)
	}
	for _, name := range []string{tbxUpdateServiceName, tbxUpdateTimerName} {
		if _, err := os.Lstat(filepath.Join(unitDir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be removed after config+uninstall, got err=%v", name, err)
		}
	}
}
