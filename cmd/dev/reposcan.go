package dev

import (
	"log"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"legendu.net/icon/cmd/icon"
	"legendu.net/icon/cmd/network"
	"legendu.net/icon/utils"
)

const (
	reposcanBinaryName    = "reposcan"
	defaultReposcanBinDir = "/usr/local/bin"
	reposcanGitHubRepo    = "mabd-dev/reposcan"
)

var (
	// Package-level seams for unit tests.
	reposcanDownload       = network.DownloadGitHubRelease
	reposcanFetchData      = icon.FetchConfigData
	reposcanRunCmd         = utils.RunCmd
	reposcanRemove         = utils.RemoveAll
	reposcanMkdirAll       = utils.MkdirAll
	reposcanBackupOrRemove = utils.BackupOrRemove
	reposcanCopyOrSymlink  = utils.CopyOrSymlink
)

// installReposcan downloads the prebuilt reposcan binary from GitHub releases
// and installs it into binDir with mode 0755.
func installReposcan(binDir string, forceSudo bool) {
	tmpdir := utils.CreateTempDir("")
	defer func() { _ = os.RemoveAll(tmpdir) }()
	downloadedFile := filepath.Join(tmpdir, reposcanBinaryName)
	reposcanDownload(
		reposcanGitHubRepo,
		"",
		map[string][]string{
			"amd64":  {"amd64"},
			"arm64":  {"arm64"},
			"linux":  {"linux"},
			"darwin": {"darwin"},
		},
		[]string{".sha256", ".tar.gz", ".zip"},
		downloadedFile,
	)
	absBinDir := utils.NormalizePath(binDir)
	dstBin := filepath.Join(absBinDir, reposcanBinaryName)
	prefix := utils.GetCommandPrefix(forceSudo, map[string]uint32{
		absBinDir: unix.W_OK | unix.R_OK | unix.X_OK,
		dstBin:    unix.W_OK | unix.R_OK,
	})
	command := utils.Format(`{prefix} mkdir -p {binDir} && {prefix} install -m 755 {src} {dst}`, map[string]string{
		"prefix": prefix,
		"binDir": absBinDir,
		"src":    downloadedFile,
		"dst":    dstBin,
	})
	reposcanRunCmd(command)
}

// configReposcanDir links or copies entries from src into dst one by one so
// machine-local state (e.g. telemetry.json, logs/) inside dst is preserved.
func configReposcanDir(src, dst string, shouldBackup, doCopy bool) {
	reposcanMkdirAll(dst, "")
	for _, entry := range utils.ReadDir(src) {
		dstEntry := filepath.Join(dst, entry.Name())
		reposcanBackupOrRemove(dstEntry, shouldBackup)
		reposcanCopyOrSymlink(filepath.Join(src, entry.Name()), dstEntry, doCopy)
	}
}

// configReposcan symlinks (or copies) the configuration of reposcan tracked in
// icon-data into ~/.config/reposcan entry by entry.
func configReposcan(cmd *cobra.Command) {
	reposcanFetchData(false, "")
	src := "~/.config/icon-data/reposcan"
	if !utils.ExistsDir(src) {
		log.Fatalf("The reposcan configuration directory %s does not exist.", src)
	}
	configReposcanDir(src, "~/.config/reposcan", utils.ShouldBackup(cmd), utils.GetBoolFlag(cmd, "copy"))
}

// uninstallReposcan removes the reposcan binary from binDir.
func uninstallReposcan(binDir string) {
	reposcanRemove(filepath.Join(utils.NormalizePath(binDir), reposcanBinaryName))
}

// Install and configure reposcan.
func reposcan(cmd *cobra.Command, _ []string) {
	if utils.GetBoolFlag(cmd, "install") {
		installReposcan(utils.GetStringFlag(cmd, "bin-dir"), utils.GetBoolFlag(cmd, "sudo"))
	}
	if utils.GetBoolFlag(cmd, "config") {
		configReposcan(cmd)
	}
	if utils.GetBoolFlag(cmd, "uninstall") {
		uninstallReposcan(utils.GetStringFlag(cmd, "bin-dir"))
	}
}

func newReposcanCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "reposcan",
		Short: "Install and configure reposcan.",
		Run:   reposcan,
	}
	cmd.Flags().BoolP("install", "i", false, "Install reposcan.")
	cmd.Flags().BoolP("uninstall", "u", false, "Uninstall reposcan.")
	cmd.Flags().BoolP("config", "c", false, "Configure reposcan.")
	cmd.Flags().BoolP("yes", "y", false, "Automatically yes to prompt questions.")
	cmd.Flags().Bool("sudo", false, "Force using sudo.")
	cmd.Flags().Bool("no-backup", false, "Do not backup existing configuration files.")
	cmd.Flags().Bool("copy", false, "Make copies (instead of symbolic links) of configuration files.")
	cmd.Flags().String("bin-dir", defaultReposcanBinDir, "Directory to install/uninstall the reposcan binary.")
	return cmd
}

// ConfigReposcanCmd registers the reposcan subcommand and its flags.
func ConfigReposcanCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newReposcanCmd())
}
