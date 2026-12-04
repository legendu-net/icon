package ai

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"legendu.net/icon/utils"
)

const (
	openCodeBinaryName    = "opencode"
	defaultOpenCodeDir    = "~/.opencode"
	defaultOpenCodeSrcBin = "~/.opencode/bin/opencode"
	defaultOpenCodeBinDir = "~/.local/bin"
	openCodeDirPerm       = 0o750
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
	if utils.GetBoolFlag(cmd, "install") {
		utils.RunCmd("set -o pipefail; curl -fsSL https://opencode.ai/v2/install | bash -s -- --no-modify-path")
		if err := linkOpenCodeBinary(defaultOpenCodeSrcBin, binDir); err != nil {
			log.Fatal(err)
		}
		log.Printf("Linked OpenCode binary to %s\n", filepath.Join(utils.NormalizePath(binDir), openCodeBinaryName))
	}
	if utils.GetBoolFlag(cmd, "config") {
		log.Println("No OpenCode configuration in icon-data yet; skipping --config.")
	}
	if utils.GetBoolFlag(cmd, "uninstall") {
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
	cmd.Flags().BoolP("config", "c", false, "Configure OpenCode CLI.")
	cmd.Flags().String("bin-dir", defaultOpenCodeBinDir, "Destination directory for the opencode symlink.")
	return cmd
}

// ConfigOpenCodeCmd registers the opencode subcommand and its flags.
func ConfigOpenCodeCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newOpenCodeCmd())
}
