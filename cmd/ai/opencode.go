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
	openCodeBinaryName       = "opencode"
	defaultOpenCodeDir       = "~/.opencode"
	defaultOpenCodeSrcBin    = "~/.opencode/bin/opencode"
	defaultOpenCodeBinDir    = "~/.local/bin"
	openCodeServiceName      = "opencode.service"
	defaultOpenCodeContainer = "agent"
	openCodeDirPerm          = 0o750
	openCodeServiceFilePerm  = 0o600
	parentDirRef             = ".."
	toolboxEnvMarkerPath     = "/run/.toolboxenv"
	openCodeToolbxPathEnv    = "%h/.gemini/antigravity-cli/bin:%h/go/bin:%h/.cargo/bin:%h/.local/bin:" +
		"/usr/local/cargo/bin:/usr/local/go/bin:/opt/venv/bin:/usr/local/bin:/usr/bin:" +
		"/usr/lib/jvm/java-25-openjdk/bin"
)

var (
	errSystemctlUnavailable = errors.New("systemctl --user is not available in this environment")
	validContainerNameRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	validSystemdPathRe      = regexp.MustCompile(`^[A-Za-z0-9/._+-]+$`)

	// Package-level seams for unit tests.
	runSystemctlUser   = defaultRunSystemctlUser
	stopUnmanagedSvc   = defaultStopUnmanagedOpenCodeService
	detectInsideToolbx = defaultIsInsideToolbx
	detectAtomicLinux  = utils.IsAtomicLinux
	detectLinux        = utils.IsLinux
)

func resolveAbsPath(p string) (string, error) {
	return filepath.Abs(utils.NormalizePath(p))
}

func isSameDestination(absSrc, absBinDir string, srcInfo os.FileInfo) (bool, error) {
	resolvedSrcDir, err := filepath.EvalSymlinks(filepath.Dir(absSrc))
	if err != nil {
		return false, fmt.Errorf("resolving source directory %s: %w", filepath.Dir(absSrc), err)
	}
	resolvedBinDir, err := filepath.EvalSymlinks(absBinDir)
	if err != nil {
		return false, fmt.Errorf("resolving bin directory %s: %w", absBinDir, err)
	}
	if filepath.Join(resolvedBinDir, openCodeBinaryName) == filepath.Join(resolvedSrcDir, filepath.Base(absSrc)) {
		return true, nil
	}

	dstBin := filepath.Join(absBinDir, openCodeBinaryName)
	dstInfo, lstatErr := os.Lstat(dstBin)
	if lstatErr != nil {
		if errors.Is(lstatErr, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("checking %s: %w", dstBin, lstatErr)
	}
	if dstInfo.IsDir() {
		return false, fmt.Errorf("destination %s is a directory", dstBin)
	}
	if dstInfo.Mode()&os.ModeSymlink == 0 && os.SameFile(srcInfo, dstInfo) {
		return true, nil
	}
	return false, nil
}

func atomicSymlink(absSrc, absBinDir string) error {
	dstBin := filepath.Join(absBinDir, openCodeBinaryName)
	tmpLink := filepath.Join(absBinDir, fmt.Sprintf(".%s.tmp.%d", openCodeBinaryName, os.Getpid()))
	if rmErr := os.Remove(tmpLink); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return fmt.Errorf("cleaning temp symlink %s: %w", tmpLink, rmErr)
	}
	if err := os.Symlink(absSrc, tmpLink); err != nil {
		return fmt.Errorf("creating temp symlink %s to %s: %w", tmpLink, absSrc, err)
	}
	if err := os.Rename(tmpLink, dstBin); err != nil {
		_ = os.Remove(tmpLink)
		return fmt.Errorf("replacing %s with symlink to %s: %w", dstBin, absSrc, err)
	}
	return nil
}

func linkOpenCodeBinary(srcBin, binDir string) error {
	absSrc, err := resolveAbsPath(srcBin)
	if err != nil {
		return fmt.Errorf("resolving source path %s: %w", srcBin, err)
	}
	absBinDir, err := resolveAbsPath(binDir)
	if err != nil {
		return fmt.Errorf("resolving bin directory %s: %w", binDir, err)
	}

	srcInfo, err := os.Stat(absSrc)
	if err != nil {
		return fmt.Errorf("opencode binary not found at %s: %w", absSrc, err)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("opencode binary path %s is a directory", absSrc)
	}

	if mkErr := os.MkdirAll(absBinDir, openCodeDirPerm); mkErr != nil {
		return fmt.Errorf("creating bin directory %s: %w", absBinDir, mkErr)
	}

	same, err := isSameDestination(absSrc, absBinDir, srcInfo)
	if err != nil {
		return err
	}
	if same {
		return nil
	}

	return atomicSymlink(absSrc, absBinDir)
}

func defaultIsInsideToolbx() bool {
	_, err := os.Stat(toolboxEnvMarkerPath)
	return err == nil
}

func defaultRunSystemctlUser(args ...string) ([]byte, error) {
	ctx := context.Background()
	if detectInsideToolbx() {
		if _, err := exec.LookPath("flatpak-spawn"); err == nil {
			cmdArgs := append([]string{"--host", "systemctl", "--user"}, args...)
			return exec.CommandContext(ctx, "flatpak-spawn", cmdArgs...).CombinedOutput()
		}
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		cmdArgs := append([]string{"--user"}, args...)
		return exec.CommandContext(ctx, "systemctl", cmdArgs...).CombinedOutput()
	}
	return nil, errSystemctlUnavailable
}

func defaultStopUnmanagedOpenCodeService(binDir string) {
	binPath := filepath.Join(utils.NormalizePath(binDir), openCodeBinaryName)
	if _, err := os.Stat(binPath); err != nil {
		return
	}
	_ = exec.CommandContext(context.Background(), binPath, "service", "stop").Run()
}

func openCodeServicePath() string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" || !filepath.IsAbs(configHome) {
		return utils.NormalizePath(filepath.Join("~", ".config", "systemd", "user", openCodeServiceName))
	}
	return filepath.Join(configHome, "systemd", "user", openCodeServiceName)
}

func resolveOpenCodeContainer(explicit string, explicitSet bool) (string, error) {
	container := explicit
	if !explicitSet {
		if detectInsideToolbx() || detectAtomicLinux() {
			container = defaultOpenCodeContainer
		} else {
			container = ""
		}
	}
	if container != "" && !validContainerNameRe.MatchString(container) {
		return "", fmt.Errorf("invalid container name %q: must match %s", container, validContainerNameRe.String())
	}
	return container, nil
}

func systemdBinPath(binDir string) (string, error) {
	absBinDir, err := resolveAbsPath(binDir)
	if err != nil {
		return "", fmt.Errorf("resolving bin directory %s: %w", binDir, err)
	}
	execBin := filepath.Join(absBinDir, openCodeBinaryName)
	if !validSystemdPathRe.MatchString(execBin) {
		return "", fmt.Errorf("opencode binary path %q contains unsupported characters", execBin)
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

type systemdUnitSpec struct {
	description   string
	containerFile string
	startArgs     string
	stopArgs      string
	toolbxPathEnv string
}

func renderSystemdUserUnit(spec *systemdUnitSpec, execBin, container string) (string, error) {
	if container != "" && !validContainerNameRe.MatchString(container) {
		return "", fmt.Errorf("invalid container name %q", container)
	}
	if container != "" {
		execStart := fmt.Sprintf(
			":/usr/bin/fish -c 'set -l c (type -q tbx; and tbx version %s 2>/dev/null; or echo %s); "+
				"echo -- $c > %%t/%s; "+
				"exec /usr/bin/toolbox run -c $c /usr/bin/env PATH=%s %s %s'",
			container, container, spec.containerFile, spec.toolbxPathEnv, execBin, spec.startArgs,
		)
		execStop := fmt.Sprintf(
			":/usr/bin/fish -c 'test -s %%t/%s; or exit 0; "+
				"set -l c (cat %%t/%s); "+
				"if contains -- $c (podman ps --format \"{{.Names}}\"); "+
				"/usr/bin/toolbox run -c $c %s %s; end'",
			spec.containerFile, spec.containerFile, execBin, spec.stopArgs,
		)
		return fmt.Sprintf(`[Unit]
Description=%s (toolbx: %s)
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
`, spec.description, container, execStart, execStop), nil
	}

	return fmt.Sprintf(`[Unit]
Description=%s
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s %s
ExecStop=%s %s
Restart=on-failure
RestartSec=5
TimeoutStopSec=30

[Install]
WantedBy=default.target
`, spec.description, execBin, spec.startArgs, execBin, spec.stopArgs), nil
}

func renderOpenCodeServiceUnit(binDir, container string) (string, error) {
	execBin, err := systemdBinPath(binDir)
	if err != nil {
		return "", err
	}
	return renderSystemdUserUnit(&systemdUnitSpec{
		description:   "OpenCode Service",
		containerFile: "opencode-container",
		startArgs:     "serve --service",
		stopArgs:      "service stop",
		toolbxPathEnv: openCodeToolbxPathEnv,
	}, execBin, container)
}

func runSystemctlStrict(args ...string) error {
	out, err := runSystemctlUser(args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("systemctl --user %s failed: %w (%s)", strings.Join(args, " "), err, msg)
		}
		return fmt.Errorf("systemctl --user %s failed: %w", strings.Join(args, " "), err)
	}
	return nil
}

func writeFileAtomic(path string, content []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, openCodeDirPerm); err != nil {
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

func installOpenCodeService(unitPath, binDir, container string) error {
	if !detectLinux() {
		log.Println("Skipping opencode.service setup on non-Linux OS.")
		return nil
	}

	unitContent, err := renderOpenCodeServiceUnit(binDir, container)
	if err != nil {
		return err
	}
	if writeErr := writeFileAtomic(unitPath, []byte(unitContent), openCodeServiceFilePerm); writeErr != nil {
		return writeErr
	}
	log.Printf("Wrote OpenCode systemd user unit to %s\n", unitPath)

	if reloadErr := runSystemctlStrict("daemon-reload"); reloadErr != nil {
		if errors.Is(reloadErr, errSystemctlUnavailable) {
			log.Printf("Warning: %v; enable and start %s manually.\n", reloadErr, openCodeServiceName)
			return nil
		}
		return reloadErr
	}

	// Stop any pre-existing unmanaged opencode daemon before systemd takes over.
	if _, activeErr := runSystemctlUser("is-active", "--quiet", openCodeServiceName); activeErr != nil {
		stopUnmanagedSvc(binDir)
	}

	if err := runSystemctlStrict("enable", openCodeServiceName); err != nil {
		return err
	}
	if err := runSystemctlStrict("restart", openCodeServiceName); err != nil {
		return err
	}
	log.Printf("Enabled and started %s\n", openCodeServiceName)
	return nil
}

func restartOpenCodeServiceIfInstalled(unitPath string) error {
	if !detectLinux() {
		return nil
	}
	if _, err := os.Stat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("checking %s: %w", unitPath, err)
	}
	if err := runSystemctlStrict("try-restart", openCodeServiceName); err != nil {
		if errors.Is(err, errSystemctlUnavailable) {
			log.Printf("Warning: %v; restart %s manually.\n", err, openCodeServiceName)
			return nil
		}
		return err
	}
	log.Printf("Restarted %s (if active)\n", openCodeServiceName)
	return nil
}

func uninstallSystemdUserUnit(
	unitPath, serviceName string,
	isLinux func() bool,
	runSystemctl func(...string) ([]byte, error),
	errUnavailable error,
) error {
	if !isLinux() {
		return nil
	}
	if _, err := os.Lstat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("checking %s: %w", unitPath, err)
	}

	if out, err := runSystemctl("disable", "--now", serviceName); err != nil {
		if !errors.Is(err, errUnavailable) {
			log.Printf("Warning: systemctl --user disable --now %s: %v (%s)\n",
				serviceName, err, strings.TrimSpace(string(out)))
		}
	}

	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", unitPath, err)
	}
	log.Printf("Removed %s\n", unitPath)

	if out, err := runSystemctl("daemon-reload"); err != nil && !errors.Is(err, errUnavailable) {
		log.Printf("Warning: systemctl --user daemon-reload: %v (%s)\n", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func uninstallOpenCodeService(unitPath string) error {
	return uninstallSystemdUserUnit(unitPath, openCodeServiceName, detectLinux, runSystemctlUser, errSystemctlUnavailable)
}

func uninstallOpenCode(opencodeDir, binDir string) error {
	dstBin := filepath.Join(utils.NormalizePath(binDir), openCodeBinaryName)
	if err := os.Remove(dstBin); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing %s: %w", dstBin, err)
	}

	opencodeDir = utils.NormalizePath(opencodeDir)
	if err := os.RemoveAll(opencodeDir); err != nil {
		return fmt.Errorf("removing %s: %w", opencodeDir, err)
	}
	return nil
}

// Install and configure OpenCode CLI.
func opencode(cmd *cobra.Command, _ []string) {
	binDir := utils.GetStringFlag(cmd, "bin-dir")
	installFlag := utils.GetBoolFlag(cmd, "install")
	configFlag := utils.GetBoolFlag(cmd, "config")
	uninstallFlag := utils.GetBoolFlag(cmd, "uninstall")
	unitPath := openCodeServicePath()

	if installFlag {
		utils.RunCmd("set -o pipefail; curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path")
		if err := linkOpenCodeBinary(defaultOpenCodeSrcBin, binDir); err != nil {
			log.Fatal(err)
		}
		log.Printf("Linked OpenCode binary to %s\n", filepath.Join(utils.NormalizePath(binDir), openCodeBinaryName))
		if !configFlag {
			if err := restartOpenCodeServiceIfInstalled(unitPath); err != nil {
				log.Fatal(err)
			}
		}
	}
	if configFlag {
		container, err := resolveOpenCodeContainer(
			utils.GetStringFlag(cmd, "container"),
			cmd.Flags().Changed("container"),
		)
		if err != nil {
			log.Fatal(err)
		}
		if err := installOpenCodeService(unitPath, binDir, container); err != nil {
			log.Fatal(err)
		}
	}
	if uninstallFlag {
		if err := uninstallOpenCodeService(unitPath); err != nil {
			log.Fatal(err)
		}
		if err := uninstallOpenCode(defaultOpenCodeDir, binDir); err != nil {
			log.Fatal(err)
		}
	}
}

func newOpenCodeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "opencode",
		Aliases: []string{"oc"},
		Short:   "Install and configure OpenCode CLI.",
		Run:     opencode,
	}
	cmd.Flags().BoolP("install", "i", false, "Install OpenCode CLI.")
	cmd.Flags().BoolP("uninstall", "u", false, "Uninstall OpenCode CLI.")
	cmd.Flags().BoolP("config", "c", false, "Configure OpenCode CLI (install and enable opencode.service).")
	cmd.Flags().String("bin-dir", defaultOpenCodeBinDir, "Destination directory for the opencode symlink.")
	cmd.Flags().String(
		"container",
		"",
		fmt.Sprintf(
			"Toolbx container name for opencode.service (auto-defaults to %s on toolbx/Atomic Linux; pass '' for native).",
			defaultOpenCodeContainer,
		),
	)
	return cmd
}

// ConfigOpenCodeCmd registers the opencode subcommand and its flags.
func ConfigOpenCodeCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newOpenCodeCmd())
}
