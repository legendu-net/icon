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

const systemctlIsActive = "is-active"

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

func TestResolvePaseoServicePrefix(t *testing.T) {
	tests := []struct {
		name      string
		prefix    string
		prefixSet bool
		install   bool
		container string
		want      string
	}{
		{
			name:      "container default prefix",
			prefix:    defaultPaseoPrefix,
			prefixSet: false,
			container: defaultPaseoContainer,
			want:      defaultPaseoContainerPrefix,
		},
		{
			name:      "native default prefix",
			prefix:    defaultPaseoPrefix,
			prefixSet: false,
			container: "",
			want:      defaultPaseoPrefix,
		},
		{
			name:      "install and config preserves install prefix in container",
			prefix:    defaultPaseoPrefix,
			prefixSet: false,
			install:   true,
			container: defaultPaseoContainer,
			want:      defaultPaseoPrefix,
		},
		{
			name:      "explicit prefix overrides container default",
			prefix:    defaultPaseoPrefix,
			prefixSet: true,
			container: defaultPaseoContainer,
			want:      defaultPaseoPrefix,
		},
		{
			name:      "explicit custom prefix with container",
			prefix:    "/opt/paseo",
			prefixSet: true,
			container: defaultPaseoContainer,
			want:      "/opt/paseo",
		},
		{
			name:      "explicit empty prefix preserved for validation",
			prefix:    "",
			prefixSet: true,
			container: defaultPaseoContainer,
			want:      "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolvePaseoServicePrefix(tc.prefix, tc.prefixSet, tc.install, tc.container); got != tc.want {
				t.Fatalf("resolvePaseoServicePrefix(%q, %v, %v, %q) = %q, want %q",
					tc.prefix, tc.prefixSet, tc.install, tc.container, got, tc.want)
			}
		})
	}
}

func TestRenderPaseoServiceUnit_ToolbxAndNative(t *testing.T) {
	toolbxUnit, err := renderPaseoServiceUnit(defaultPaseoContainerPrefix, "agent")
	if err != nil {
		t.Fatalf("render toolbx unit: %v", err)
	}
	for _, want := range []string{
		"Description=Paseo Daemon (toolbx: agent)",
		"ExecStart=/usr/bin/fish -c 'tbx_service start -b agent paseo /usr/local/bin/paseo daemon run'",
		"ExecStop=/usr/bin/fish -c 'tbx_service stop paseo /usr/local/bin/paseo daemon stop'",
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
	if strings.Contains(nativeUnit, "toolbox") || strings.Contains(nativeUnit, "tbx_service") {
		t.Fatalf("native unit should not reference toolbox or tbx_service:\n%s", nativeUnit)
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
		if len(args) > 0 && args[0] == systemctlIsActive {
			return nil, errors.New("inactive")
		}
		return nil, nil
	}
	stoppedUnmanaged := false
	paseoStopUnmanaged = func(_, _ string) { stoppedUnmanaged = true }

	unitPath := filepath.Join(t.TempDir(), "systemd", "user", paseoServiceName)
	if err := installPaseoService(unitPath, "/opt/paseo", "agent"); err != nil {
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
	if err := runPaseo(paseoOptions{
		unitPath: unitPath,
		prefix:   prefix,
		install:  true,
		config:   true,
	}); err != nil {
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
	if err := runPaseo(paseoOptions{
		unitPath: unitPath,
		prefix:   prefix,
		install:  true,
	}); err != nil {
		t.Fatalf("runPaseo -i failed: %v", err)
	}
	if !slices.Equal(calls, []string{"try-restart paseo.service"}) {
		t.Fatalf("-i systemctl calls = %v, want [try-restart paseo.service]", calls)
	}
}

func TestRunPaseo_ServicePrefixResolution(t *testing.T) {
	tests := []struct {
		name              string
		opts              paseoOptions
		wantUnitSnippets  []string
		wantStopPrefix    string
		wantStopContainer string
	}{
		{
			name: "container default uses /usr/local/bin/paseo",
			opts: paseoOptions{
				prefix: defaultPaseoPrefix,
				config: true,
			},
			wantUnitSnippets: []string{
				"/usr/local/bin/paseo daemon run",
				"/usr/local/bin/paseo daemon stop",
			},
			wantStopPrefix:    defaultPaseoContainerPrefix,
			wantStopContainer: defaultPaseoContainer,
		},
		{
			name: "explicit prefix overrides container default",
			opts: paseoOptions{
				prefix:    defaultPaseoPrefix,
				prefixSet: true,
				config:    true,
			},
			wantUnitSnippets: []string{
				"%h/.local/bin/paseo daemon run",
				"%h/.local/bin/paseo daemon stop",
			},
			wantStopPrefix:    defaultPaseoPrefix,
			wantStopContainer: defaultPaseoContainer,
		},
		{
			name: "install and config uses install prefix in container",
			opts: paseoOptions{
				prefix:  defaultPaseoPrefix,
				install: true,
				config:  true,
			},
			wantUnitSnippets: []string{
				"%h/.local/bin/paseo daemon run",
				"%h/.local/bin/paseo daemon stop",
			},
			wantStopPrefix:    defaultPaseoPrefix,
			wantStopContainer: defaultPaseoContainer,
		},
		{
			name: "native override uses home local prefix",
			opts: paseoOptions{
				prefix:       defaultPaseoPrefix,
				container:    "",
				containerSet: true,
				config:       true,
			},
			wantUnitSnippets: []string{
				"ExecStart=%h/.local/bin/paseo daemon run",
				"ExecStop=%h/.local/bin/paseo daemon stop",
			},
			wantStopPrefix:    defaultPaseoPrefix,
			wantStopContainer: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubPaseoEnv(t)
			t.Setenv("HOME", t.TempDir())
			paseoDetectLinux = func() bool { return true }
			paseoDetectInsideTbx = func() bool { return false }
			paseoDetectAtomicLinux = func() bool { return true }
			paseoRunNPM = func(_ ...string) error { return nil }
			paseoRunSystemctl = func(args ...string) ([]byte, error) {
				if len(args) > 0 && args[0] == systemctlIsActive {
					return nil, errors.New("inactive")
				}
				return nil, nil
			}

			var stopPrefix, stopContainer string
			paseoStopUnmanaged = func(prefix, container string) {
				stopPrefix = prefix
				stopContainer = container
			}

			opts := tc.opts
			opts.unitPath = filepath.Join(t.TempDir(), paseoServiceName)
			if err := runPaseo(opts); err != nil {
				t.Fatalf("runPaseo failed: %v", err)
			}
			content, err := os.ReadFile(opts.unitPath)
			if err != nil {
				t.Fatalf("read unit file: %v", err)
			}
			for _, want := range tc.wantUnitSnippets {
				if !strings.Contains(string(content), want) {
					t.Fatalf("unit missing %q:\n%s", want, content)
				}
			}
			if stopPrefix != tc.wantStopPrefix || stopContainer != tc.wantStopContainer {
				t.Fatalf("stopUnmanaged got (%q, %q), want (%q, %q)",
					stopPrefix, stopContainer, tc.wantStopPrefix, tc.wantStopContainer)
			}
		})
	}
}

func TestDefaultPaseoStopUnmanaged_HostToContainerSkipsHostStat(t *testing.T) {
	stubPaseoEnv(t)
	paseoDetectInsideTbx = func() bool { return false }

	fakeBin := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "toolbox.args")

	tbxScript := filepath.Join(fakeBin, "tbx")
	//nolint:gosec // test stub script must be executable
	if err := os.WriteFile(tbxScript, []byte("#!/bin/sh\necho agent-2026\n"), 0o700); err != nil {
		t.Fatalf("write fake tbx: %v", err)
	}
	toolboxScript := filepath.Join(fakeBin, "toolbox")
	//nolint:gosec // test stub script must be executable
	if err := os.WriteFile(
		toolboxScript,
		[]byte("#!/bin/sh\nprintf '%s\\n' \"$*\" > \""+logFile+"\"\n"),
		0o700,
	); err != nil {
		t.Fatalf("write fake toolbox: %v", err)
	}
	t.Setenv("PATH", fakeBin)

	missingHostPrefix := filepath.Join(t.TempDir(), "container-only-prefix")
	defaultPaseoStopUnmanaged(missingHostPrefix, "agent")

	gotBytes, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("expected toolbox to be invoked even when binary is absent on host: %v", err)
	}
	want := "run -c agent-2026 " + filepath.Join(missingHostPrefix, "bin", "paseo") + " daemon stop"
	if got := strings.TrimSpace(string(gotBytes)); got != want {
		t.Fatalf("toolbox args = %q, want %q", got, want)
	}
}
