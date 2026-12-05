package ai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
	"legendu.net/icon/utils"
)

const (
	paseoBinaryName       = "paseo"
	paseoNPMPackage       = "@getpaseo/cli"
	defaultPaseoPrefix    = "~/.local"
	paseoServiceName      = "paseo.service"
	defaultPaseoContainer = "jupyterhub-ds"
	paseoDirPerm          = 0o750
	paseoServiceFilePerm  = 0o600
	paseoToolboxEnvMarker = "/run/.toolboxenv"
	paseoToolbxPathEnv    = "%h/.gemini/antigravity-cli/bin:%h/go/bin:%h/.cargo/bin:%h/.local/bin:" +
		"/usr/local/cargo/bin:/usr/local/go/bin:/opt/venv/bin:/usr/local/bin:/usr/bin:" +
		"/usr/lib/jvm/java-25-openjdk/bin"
)

var (
	errPaseoSystemctlUnavailable = errors.New("systemctl --user is not available in this environment")
	paseoValidContainerRe        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	paseoValidSystemdPathRe      = regexp.MustCompile(`^[A-Za-z0-9/._+-]+$`)

	// Package-level seams for unit tests.
	paseoRunSystemctl      = defaultPaseoRunSystemctl
	paseoStopUnmanaged     = defaultPaseoStopUnmanaged
	paseoRunNPM            = defaultPaseoRunNPM
	paseoDetectInsideTbx   = defaultPaseoIsInsideToolbx
	paseoDetectAtomicLinux = utils.IsAtomicLinux
	paseoDetectLinux       = utils.IsLinux
)

func defaultPaseoIsInsideToolbx() bool {
	_, err := os.Stat(paseoToolboxEnvMarker)
	return err == nil
}

func defaultPaseoRunSystemctl(args ...string) ([]byte, error) {
	ctx := context.Background()
	if paseoDetectInsideTbx() {
		if _, err := exec.LookPath("flatpak-spawn"); err == nil {
			cmdArgs := append([]string{"--host", "systemctl", "--user"}, args...)
			return exec.CommandContext(ctx, "flatpak-spawn", cmdArgs...).CombinedOutput()
		}
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		cmdArgs := append([]string{"--user"}, args...)
		return exec.CommandContext(ctx, "systemctl", cmdArgs...).CombinedOutput()
	}
	return nil, errPaseoSystemctlUnavailable
}

func resolvePaseoPrefix(prefix string) (string, error) {
	if strings.TrimSpace(prefix) == "" {
		return "", errors.New("paseo prefix cannot be empty")
	}
	absPrefix, err := filepath.Abs(utils.NormalizePath(prefix))
	if err != nil {
		return "", fmt.Errorf("resolving prefix directory %s: %w", prefix, err)
	}
	return absPrefix, nil
}

func defaultPaseoStopUnmanaged(prefix, container string) {
	absPrefix, err := resolvePaseoPrefix(prefix)
	if err != nil {
		return
	}
	binPath := filepath.Join(absPrefix, "bin", paseoBinaryName)
	if _, err := os.Stat(binPath); err != nil {
		return
	}
	ctx := context.Background()
	if container != "" && !paseoDetectInsideTbx() {
		target := container
		if _, tbxErr := exec.LookPath("tbx"); tbxErr == nil {
			if out, verErr := exec.CommandContext(ctx, "tbx", "version", container).Output(); verErr == nil {
				if resolved := strings.TrimSpace(string(out)); resolved != "" {
					target = resolved
				}
			}
		}
		if _, tbErr := exec.LookPath("toolbox"); tbErr == nil {
			_ = exec.CommandContext(ctx, "toolbox", "run", "-c", target, binPath, "daemon", "stop").Run()
			return
		}
	}
	_ = exec.CommandContext(ctx, binPath, "daemon", "stop").Run()
}

func defaultPaseoRunNPM(args ...string) error {
	cmd := exec.CommandContext(context.Background(), "npm", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func paseoServicePath() string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" || !filepath.IsAbs(configHome) {
		return utils.NormalizePath(filepath.Join("~", ".config", "systemd", "user", paseoServiceName))
	}
	return filepath.Join(configHome, "systemd", "user", paseoServiceName)
}

func resolvePaseoContainer(explicit string, explicitSet bool) (string, error) {
	container := explicit
	if !explicitSet {
		if paseoDetectInsideTbx() || paseoDetectAtomicLinux() {
			container = defaultPaseoContainer
		} else {
			container = ""
		}
	}
	if container != "" && !paseoValidContainerRe.MatchString(container) {
		return "", fmt.Errorf("invalid container name %q: must match %s", container, paseoValidContainerRe.String())
	}
	return container, nil
}

func paseoSystemdBinPath(prefix string) (string, error) {
	absPrefix, err := resolvePaseoPrefix(prefix)
	if err != nil {
		return "", err
	}
	execBin := filepath.Join(absPrefix, "bin", paseoBinaryName)
	if !paseoValidSystemdPathRe.MatchString(execBin) {
		return "", fmt.Errorf("paseo binary path %q contains unsupported characters", execBin)
	}
	if homeDir, homeErr := os.UserHomeDir(); homeErr == nil && homeDir != "" {
		cleanHome := filepath.Clean(homeDir)
		rel, relErr := filepath.Rel(cleanHome, execBin)
		if relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			execBin = filepath.Join("%h", rel)
		}
	}
	return execBin, nil
}

func renderPaseoServiceUnit(prefix, container string) (string, error) {
	if container != "" && !paseoValidContainerRe.MatchString(container) {
		return "", fmt.Errorf("invalid container name %q", container)
	}
	execBin, err := paseoSystemdBinPath(prefix)
	if err != nil {
		return "", err
	}

	if container != "" {
		execStart := fmt.Sprintf(
			":/usr/bin/fish -c 'set -l c (type -q tbx; and tbx version %s 2>/dev/null; or echo %s); "+
				"echo -- $c > %%t/paseo-container; "+
				"exec /usr/bin/toolbox run -c $c /usr/bin/env PATH=%s %s daemon run'",
			container, container, paseoToolbxPathEnv, execBin,
		)
		execStop := fmt.Sprintf(
			":/usr/bin/fish -c 'test -s %%t/paseo-container; or exit 0; "+
				"set -l c (cat %%t/paseo-container); "+
				"if contains -- $c (podman ps --format \"{{.Names}}\"); "+
				"/usr/bin/toolbox run -c $c %s daemon stop; end'",
			execBin,
		)
		return fmt.Sprintf(`[Unit]
Description=Paseo Daemon (toolbx: %s)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s
ExecStop=%s
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

[Install]
WantedBy=default.target
`, container, execStart, execStop), nil
	}

	return fmt.Sprintf(`[Unit]
Description=Paseo Daemon
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s daemon run
ExecStop=%s daemon stop
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

[Install]
WantedBy=default.target
`, execBin, execBin), nil
}

func paseoRunSystemctlStrict(args ...string) error {
	out, err := paseoRunSystemctl(args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("systemctl --user %s failed: %w (%s)", strings.Join(args, " "), err, msg)
		}
		return fmt.Errorf("systemctl --user %s failed: %w", strings.Join(args, " "), err)
	}
	return nil
}

func paseoWriteFileAtomic(path string, content []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, paseoDirPerm); err != nil {
		return fmt.Errorf("creating directory %s: %w", dir, err)
	}
	tmpFile, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }

	if err := tmpFile.Chmod(perm); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, err)
	}
	if _, err := tmpFile.Write(content); err != nil {
		_ = tmpFile.Close()
		cleanup()
		return fmt.Errorf("writing temp file %s: %w", tmpPath, err)
	}
	if err := tmpFile.Close(); err != nil {
		cleanup()
		return fmt.Errorf("closing temp file %s: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		cleanup()
		return fmt.Errorf("replacing %s: %w", path, err)
	}
	return nil
}

func installPaseoPackage(prefix string) error {
	absPrefix, err := resolvePaseoPrefix(prefix)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absPrefix, paseoDirPerm); err != nil {
		return fmt.Errorf("creating prefix directory %s: %w", absPrefix, err)
	}
	return paseoRunNPM("install", "-g", "--prefix", absPrefix, paseoNPMPackage)
}

func uninstallPaseoPackage(prefix string) error {
	absPrefix, err := resolvePaseoPrefix(prefix)
	if err != nil {
		return err
	}
	return paseoRunNPM("uninstall", "-g", "--prefix", absPrefix, paseoNPMPackage)
}

func installPaseoService(unitPath, prefix, container string) error {
	if !paseoDetectLinux() {
		log.Println("Skipping paseo.service setup on non-Linux OS.")
		return nil
	}

	unitContent, err := renderPaseoServiceUnit(prefix, container)
	if err != nil {
		return err
	}
	if writeErr := paseoWriteFileAtomic(unitPath, []byte(unitContent), paseoServiceFilePerm); writeErr != nil {
		return writeErr
	}
	log.Printf("Wrote Paseo systemd user unit to %s\n", unitPath)

	if reloadErr := paseoRunSystemctlStrict("daemon-reload"); reloadErr != nil {
		if errors.Is(reloadErr, errPaseoSystemctlUnavailable) {
			log.Printf("Warning: %v; enable and start %s manually.\n", reloadErr, paseoServiceName)
			return nil
		}
		return reloadErr
	}

	if _, activeErr := paseoRunSystemctl("is-active", "--quiet", paseoServiceName); activeErr != nil {
		paseoStopUnmanaged(prefix, container)
	}

	if err := paseoRunSystemctlStrict("enable", paseoServiceName); err != nil {
		return err
	}
	if err := paseoRunSystemctlStrict("restart", paseoServiceName); err != nil {
		return err
	}
	log.Printf("Enabled and started %s\n", paseoServiceName)
	return nil
}

func restartPaseoServiceIfInstalled(unitPath string) error {
	if !paseoDetectLinux() {
		return nil
	}
	if _, err := os.Stat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("checking %s: %w", unitPath, err)
	}
	if err := paseoRunSystemctlStrict("try-restart", paseoServiceName); err != nil {
		if errors.Is(err, errPaseoSystemctlUnavailable) {
			log.Printf("Warning: %v; restart %s manually.\n", err, paseoServiceName)
			return nil
		}
		return err
	}
	log.Printf("Restarted %s (if active)\n", paseoServiceName)
	return nil
}

func uninstallPaseoService(unitPath string) error {
	if !paseoDetectLinux() {
		return nil
	}
	if _, err := os.Lstat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("checking %s: %w", unitPath, err)
	}

	if out, err := paseoRunSystemctl("disable", "--now", paseoServiceName); err != nil {
		if !errors.Is(err, errPaseoSystemctlUnavailable) {
			log.Printf("Warning: systemctl --user disable --now %s: %v (%s)\n",
				paseoServiceName, err, strings.TrimSpace(string(out)))
		}
	}

	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", unitPath, err)
	}
	log.Printf("Removed %s\n", unitPath)

	if out, err := paseoRunSystemctl("daemon-reload"); err != nil && !errors.Is(err, errPaseoSystemctlUnavailable) {
		log.Printf("Warning: systemctl --user daemon-reload: %v (%s)\n", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func runPaseo(
	unitPath, prefix, containerFlag string,
	containerSet, installFlag, configFlag, uninstallFlag bool,
) error {
	if installFlag {
		if err := installPaseoPackage(prefix); err != nil {
			return err
		}
		if !configFlag {
			if err := restartPaseoServiceIfInstalled(unitPath); err != nil {
				return err
			}
		}
	}
	if configFlag {
		container, err := resolvePaseoContainer(containerFlag, containerSet)
		if err != nil {
			return err
		}
		if err := installPaseoService(unitPath, prefix, container); err != nil {
			return err
		}
	}
	if uninstallFlag {
		if err := uninstallPaseoService(unitPath); err != nil {
			return err
		}
		if err := uninstallPaseoPackage(prefix); err != nil {
			return err
		}
	}
	return nil
}

// Install and configure Paseo CLI.
func paseo(cmd *cobra.Command, _ []string) {
	err := runPaseo(
		paseoServicePath(),
		utils.GetStringFlag(cmd, "prefix"),
		utils.GetStringFlag(cmd, "container"),
		cmd.Flags().Changed("container"),
		utils.GetBoolFlag(cmd, "install"),
		utils.GetBoolFlag(cmd, "config"),
		utils.GetBoolFlag(cmd, "uninstall"),
	)
	if err != nil {
		log.Fatal(err)
	}
}

func newPaseoCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "paseo",
		Short: "Install and configure Paseo CLI.",
		Run:   paseo,
	}
	cmd.Flags().BoolP("install", "i", false, "Install or upgrade Paseo CLI (@getpaseo/cli).")
	cmd.Flags().BoolP("uninstall", "u", false, "Uninstall Paseo CLI and paseo.service.")
	cmd.Flags().BoolP("config", "c", false, "Configure Paseo CLI (install and enable paseo.service).")
	cmd.Flags().String("prefix", defaultPaseoPrefix, "npm global prefix directory for Paseo CLI.")
	cmd.Flags().String(
		"container",
		"",
		"Toolbx container name for paseo.service (auto-defaults to jupyterhub-ds on toolbx/Atomic Linux; pass '' for native).",
	)
	return cmd
}

// ConfigPaseoCmd registers the paseo subcommand and its flags.
func ConfigPaseoCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newPaseoCmd())
}
