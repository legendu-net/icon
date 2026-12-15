package virtualization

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
	defaultTbxBase       = "agent"
	tbxUpdateServiceName = "tbx-update.service"
	tbxUpdateTimerName   = "tbx-update.timer"
	tbxSystemdDirPerm    = 0o750
	tbxUnitFilePerm      = 0o600
	tbxToolboxEnvMarker  = "/run/.toolboxenv"
)

var (
	errTbxSystemctlUnavailable = errors.New("systemctl --user is not available in this environment")
	tbxValidBaseRe             = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

	// Package-level seams for unit tests.
	tbxRunSystemctl    = defaultTbxRunSystemctl
	tbxDetectInsideTbx = defaultTbxIsInsideToolbx
	tbxDetectLinux     = utils.IsLinux
)

func defaultTbxIsInsideToolbx() bool {
	_, err := os.Stat(tbxToolboxEnvMarker)
	return err == nil
}

func defaultTbxRunSystemctl(args ...string) ([]byte, error) {
	ctx := context.Background()
	if tbxDetectInsideTbx() {
		if _, err := exec.LookPath("flatpak-spawn"); err == nil {
			cmdArgs := append([]string{"--host", "systemctl", "--user"}, args...)
			return exec.CommandContext(ctx, "flatpak-spawn", cmdArgs...).CombinedOutput()
		}
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		cmdArgs := append([]string{"--user"}, args...)
		return exec.CommandContext(ctx, "systemctl", cmdArgs...).CombinedOutput()
	}
	return nil, errTbxSystemctlUnavailable
}

func tbxSystemdUserDir() string {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" || !filepath.IsAbs(configHome) {
		return utils.NormalizePath(filepath.Join("~", ".config", "systemd", "user"))
	}
	return filepath.Join(configHome, "systemd", "user")
}

func validateTbxBase(base string) error {
	if !tbxValidBaseRe.MatchString(base) {
		return fmt.Errorf("invalid base container name %q: must match %s", base, tbxValidBaseRe.String())
	}
	return nil
}

func renderTbxUpdateServiceUnit(base string) (string, error) {
	if err := validateTbxBase(base); err != nil {
		return "", err
	}
	return fmt.Sprintf(`[Unit]
Description=Pull latest %s toolbox image and create new container if updated
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/fish -c 'tbx new %s'
`, base, base), nil
}

func renderTbxUpdateTimerUnit(base string) (string, error) {
	if err := validateTbxBase(base); err != nil {
		return "", err
	}
	return fmt.Sprintf(`[Unit]
Description=Daily update of %s toolbox image and container

[Timer]
OnCalendar=daily
RandomizedDelaySec=15m
Persistent=true

[Install]
WantedBy=timers.target
`, base), nil
}

func tbxRunSystemctlStrict(args ...string) error {
	out, err := tbxRunSystemctl(args...)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("systemctl --user %s failed: %w (%s)", strings.Join(args, " "), err, msg)
		}
		return fmt.Errorf("systemctl --user %s failed: %w", strings.Join(args, " "), err)
	}
	return nil
}

func writeTbxUnitFile(path, content string) (retErr error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, tbxSystemdDirPerm); err != nil {
		return fmt.Errorf("creating directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if retErr != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if chmodErr := tmp.Chmod(tbxUnitFilePerm); chmodErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %s: %w", tmpPath, chmodErr)
	}
	if _, writeErr := tmp.WriteString(content); writeErr != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing temp file %s: %w", tmpPath, writeErr)
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return fmt.Errorf("closing temp file %s: %w", tmpPath, closeErr)
	}
	if renameErr := os.Rename(tmpPath, path); renameErr != nil {
		return fmt.Errorf("replacing %s: %w", path, renameErr)
	}
	return nil
}

func installTbxUpdateUnits(unitDir, base string) error {
	if !tbxDetectLinux() {
		log.Println("Skipping tbx-update systemd user units setup on non-Linux OS.")
		return nil
	}

	serviceContent, err := renderTbxUpdateServiceUnit(base)
	if err != nil {
		return err
	}
	timerContent, err := renderTbxUpdateTimerUnit(base)
	if err != nil {
		return err
	}

	servicePath := filepath.Join(unitDir, tbxUpdateServiceName)
	timerPath := filepath.Join(unitDir, tbxUpdateTimerName)
	if writeErr := writeTbxUnitFile(servicePath, serviceContent); writeErr != nil {
		return writeErr
	}
	log.Printf("Wrote %s to %s\n", tbxUpdateServiceName, servicePath)

	if writeErr := writeTbxUnitFile(timerPath, timerContent); writeErr != nil {
		return writeErr
	}
	log.Printf("Wrote %s to %s\n", tbxUpdateTimerName, timerPath)

	if reloadErr := tbxRunSystemctlStrict("daemon-reload"); reloadErr != nil {
		if errors.Is(reloadErr, errTbxSystemctlUnavailable) {
			log.Printf("Warning: %v; enable and start %s manually.\n", reloadErr, tbxUpdateTimerName)
			return nil
		}
		return reloadErr
	}
	if enableErr := tbxRunSystemctlStrict("enable", "--now", tbxUpdateTimerName); enableErr != nil {
		return enableErr
	}
	log.Printf("Enabled and started %s\n", tbxUpdateTimerName)
	return nil
}

func tbxUnitExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("checking %s: %w", path, err)
}

func uninstallTbxUpdateUnits(unitDir string) error {
	if !tbxDetectLinux() {
		log.Println("Skipping tbx-update systemd user units uninstall on non-Linux OS.")
		return nil
	}

	servicePath := filepath.Join(unitDir, tbxUpdateServiceName)
	timerPath := filepath.Join(unitDir, tbxUpdateTimerName)

	serviceExists, err := tbxUnitExists(servicePath)
	if err != nil {
		return err
	}
	timerExists, err := tbxUnitExists(timerPath)
	if err != nil {
		return err
	}
	if !serviceExists && !timerExists {
		return nil
	}

	if out, disableErr := tbxRunSystemctl("disable", "--now", tbxUpdateTimerName); disableErr != nil {
		if !errors.Is(disableErr, errTbxSystemctlUnavailable) {
			log.Printf("Warning: systemctl --user disable --now %s: %v (%s)\n",
				tbxUpdateTimerName, disableErr, strings.TrimSpace(string(out)))
		}
	}

	for _, unitPath := range []string{timerPath, servicePath} {
		rmErr := os.Remove(unitPath)
		if rmErr != nil {
			if errors.Is(rmErr, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("removing %s: %w", unitPath, rmErr)
		}
		log.Printf("Removed %s\n", unitPath)
	}

	if out, reloadErr := tbxRunSystemctl("daemon-reload"); reloadErr != nil && !errors.Is(reloadErr, errTbxSystemctlUnavailable) {
		log.Printf("Warning: systemctl --user daemon-reload: %v (%s)\n", reloadErr, strings.TrimSpace(string(out)))
	}
	return nil
}

type tbxOptions struct {
	unitDir   string
	base      string
	config    bool
	uninstall bool
}

func runTbx(opts tbxOptions) error {
	if opts.config {
		if err := installTbxUpdateUnits(opts.unitDir, opts.base); err != nil {
			return err
		}
	}
	if opts.uninstall {
		if err := uninstallTbxUpdateUnits(opts.unitDir); err != nil {
			return err
		}
	}
	return nil
}

// Configure and manage tbx-update systemd user units.
func tbx(cmd *cobra.Command, _ []string) {
	err := runTbx(tbxOptions{
		unitDir:   tbxSystemdUserDir(),
		base:      utils.GetStringFlag(cmd, "base"),
		config:    utils.GetBoolFlag(cmd, "config"),
		uninstall: utils.GetBoolFlag(cmd, "uninstall"),
	})
	if err != nil {
		log.Fatal(err)
	}
}

func newTbxCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tbx",
		Short: "Configure tbx-update systemd user service and timer.",
		Run:   tbx,
	}
	cmd.Flags().BoolP("config", "c", false, "Install and enable tbx-update.service and tbx-update.timer.")
	cmd.Flags().BoolP("uninstall", "u", false, "Disable and remove tbx-update.service and tbx-update.timer.")
	cmd.Flags().StringP("base", "b", defaultTbxBase, "Base toolbox container name passed to 'tbx new <base>'.")
	return cmd
}

// ConfigTbxCmd registers the tbx subcommand and its flags.
func ConfigTbxCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newTbxCmd())
}
