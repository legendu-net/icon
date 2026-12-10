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
	paseoBinaryName             = "paseo"
	paseoNPMPackage             = "@getpaseo/cli"
	defaultPaseoPrefix          = "~/.local"
	defaultPaseoContainerPrefix = "/usr/local"
	paseoServiceName            = "paseo.service"
	defaultPaseoContainer       = "agent"
	paseoDirPerm                = 0o750
	paseoServiceFilePerm        = 0o600
	paseoToolboxEnvMarker       = "/run/.toolboxenv"
	paseoToolbxPathEnv          = "%h/.gemini/antigravity-cli/bin:%h/go/bin:%h/.cargo/bin:%h/.local/bin:" +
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
	if _, err := os.Stat(binPath); err != nil {
		return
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

func resolvePaseoServicePrefix(prefix string, prefixSet, install bool, container string) string {
	if !prefixSet && !install && container != "" {
		return defaultPaseoContainerPrefix
	}
	return prefix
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
		if relErr == nil && rel != parentDirRef && !strings.HasPrefix(rel, parentDirRef+string(filepath.Separator)) {
			execBin = filepath.Join("%h", rel)
		}
	}
	return execBin, nil
}

func renderPaseoServiceUnit(prefix, container string) (string, error) {
	execBin, err := paseoSystemdBinPath(prefix)
	if err != nil {
		return "", err
	}
	return renderSystemdUserUnit(&systemdUnitSpec{
		description:   "Paseo Daemon",
		containerFile: "paseo-container",
		startArgs:     "daemon run",
		stopArgs:      "daemon stop",
		toolbxPathEnv: paseoToolbxPathEnv,
	}, execBin, container)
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

func removeBundledPaseoClaudeBinaries(absPrefix string) error {
	anthropicDir := filepath.Join(
		absPrefix, "lib", "node_modules", "@getpaseo", "cli", "node_modules", "@anthropic-ai",
	)
	entries, err := os.ReadDir(anthropicDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading %s: %w", anthropicDir, err)
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "claude-agent-sdk-") {
			continue
		}
		candidate := filepath.Join(anthropicDir, entry.Name(), "claude")
		info, statErr := os.Lstat(candidate)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("checking bundled claude binary %s: %w", candidate, statErr)
		}
		if info.IsDir() {
			continue
		}
		if rmErr := os.Remove(candidate); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return fmt.Errorf("removing bundled claude binary %s: %w", candidate, rmErr)
		}
		log.Printf("Removed unused bundled Claude binary %s\n", candidate)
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
	if err := paseoRunNPM("install", "-g", "--prefix", absPrefix, paseoNPMPackage); err != nil {
		return err
	}
	return removeBundledPaseoClaudeBinaries(absPrefix)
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
	if writeErr := writeFileAtomic(unitPath, []byte(unitContent), paseoServiceFilePerm); writeErr != nil {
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
	return uninstallSystemdUserUnit(
		unitPath,
		paseoServiceName,
		paseoDetectLinux,
		paseoRunSystemctl,
		errPaseoSystemctlUnavailable,
	)
}

type paseoOptions struct {
	unitPath     string
	prefix       string
	prefixSet    bool
	container    string
	containerSet bool
	install      bool
	config       bool
	uninstall    bool
}

func runPaseo(opts paseoOptions) error {
	if opts.install {
		if err := installPaseoPackage(opts.prefix); err != nil {
			return err
		}
		if !opts.config {
			if err := restartPaseoServiceIfInstalled(opts.unitPath); err != nil {
				return err
			}
		}
	}
	if opts.config {
		container, err := resolvePaseoContainer(opts.container, opts.containerSet)
		if err != nil {
			return err
		}
		servicePrefix := resolvePaseoServicePrefix(opts.prefix, opts.prefixSet, opts.install, container)
		if err := installPaseoService(opts.unitPath, servicePrefix, container); err != nil {
			return err
		}
	}
	if opts.uninstall {
		if err := uninstallPaseoService(opts.unitPath); err != nil {
			return err
		}
		if err := uninstallPaseoPackage(opts.prefix); err != nil {
			return err
		}
	}
	return nil
}

// Install and configure Paseo CLI.
func paseo(cmd *cobra.Command, _ []string) {
	err := runPaseo(paseoOptions{
		unitPath:     paseoServicePath(),
		prefix:       utils.GetStringFlag(cmd, "prefix"),
		prefixSet:    cmd.Flags().Changed("prefix"),
		container:    utils.GetStringFlag(cmd, "container"),
		containerSet: cmd.Flags().Changed("container"),
		install:      utils.GetBoolFlag(cmd, "install"),
		config:       utils.GetBoolFlag(cmd, "config"),
		uninstall:    utils.GetBoolFlag(cmd, "uninstall"),
	})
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
	cmd.Flags().String(
		"prefix",
		defaultPaseoPrefix,
		fmt.Sprintf(
			"npm global prefix directory for Paseo CLI (paseo.service defaults to %s when running in a container).",
			defaultPaseoContainerPrefix,
		),
	)
	cmd.Flags().String(
		"container",
		"",
		fmt.Sprintf(
			"Toolbx container name for paseo.service (auto-defaults to %s on toolbx/Atomic Linux; pass '' for native).",
			defaultPaseoContainer,
		),
	)
	return cmd
}

// ConfigPaseoCmd registers the paseo subcommand and its flags.
func ConfigPaseoCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newPaseoCmd())
}
