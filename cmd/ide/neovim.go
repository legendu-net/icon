package ide

import (
	"errors"
	"log"
	"os"
	"runtime"

	"github.com/spf13/cobra"
	"legendu.net/icon/cmd/icon"
	"legendu.net/icon/utils"
)

// Install and configure Neovim.
func neovim(cmd *cobra.Command, _ []string) {
	setupNeovim(
		utils.GetBoolFlag(cmd, "install"),
		utils.GetBoolFlag(cmd, "config"),
		utils.GetBoolFlag(cmd, "uninstall"),
		utils.GetBoolFlag(cmd, "brew"),
		utils.BuildYesFlag(cmd),
		utils.ShouldBackup(cmd), utils.GetBoolFlag(cmd, "copy"))
}

func configNeovim(backup, doCopy bool) {
	icon.FetchConfigData(false, "")
	src, err := icon.EnsureNamedRepo("nvim")
	if errors.Is(err, icon.ErrRepoNotFound) && utils.ExistsDir("~/.config/icon-data/nvim") {
		src = "~/.config/icon-data/nvim"
	} else if err != nil {
		log.Fatalf("Failed to sync nvim config repo (try running `icon data` to update ~/.config/icon-data): %v", err)
	}
	dst := "~/.config/nvim"
	srcInfo, srcErr := os.Lstat(utils.NormalizePath(src))
	dstInfo, dstErr := os.Lstat(utils.NormalizePath(dst))
	if srcErr != nil || dstErr != nil || !os.SameFile(srcInfo, dstInfo) {
		utils.BackupOrRemove(dst, backup)
		utils.CopyOrSymlink(src, dst, doCopy)
	}
}

func setupNeovim(install, config, uninstall, brew bool, yesStr string, backup, doCopy bool) {
	if install {
		if runtime.GOOS == "darwin" || brew || utils.IsUniversalBlue() {
			utils.BrewInstallSafe([]string{"neovim"})
		} else if utils.IsDebianUbuntuSeries() {
			command := utils.Format(`{prefix} apt-get {yesStr} update \
					&& {prefix} apt-get {yesStr} install neovim`, map[string]string{
				"prefix": utils.GetCommandPrefix(
					true,
					map[string]uint32{},
				),
				"yesStr": yesStr,
			})
			utils.RunCmd(command)
		} else if utils.IsFedoraSeries() {
			command := utils.Format("{prefix} dnf {yesStr} install neovim", map[string]string{
				"prefix": utils.GetCommandPrefix(
					true,
					map[string]uint32{},
				),
				"yesStr": yesStr,
			})
			utils.RunCmd(command)
		}
	}
	if config {
		configNeovim(backup, doCopy)
	}
	if uninstall {
		if runtime.GOOS == "darwin" || brew || utils.IsUniversalBlue() {
			utils.RunCmd("brew uninstall neovim")
		} else if utils.IsDebianUbuntuSeries() {
			command := utils.Format("{prefix} apt-get {yesStr} purge neovim", map[string]string{
				"prefix": utils.GetCommandPrefix(
					true,
					map[string]uint32{},
				),
				"yesStr": yesStr,
			})
			utils.RunCmd(command)
		} else if utils.IsFedoraSeries() {
			command := utils.Format("{prefix} dnf {yesStr} remove neovim", map[string]string{
				"prefix": utils.GetCommandPrefix(
					true,
					map[string]uint32{},
				),
				"yesStr": yesStr,
			})
			utils.RunCmd(command)
		}
	}
}

var neovimCmd = &cobra.Command{
	Use:     "neovim",
	Aliases: []string{"nvim"},
	Short:   "Install and configure Neovim.",
	//Args:  cobra.ExactArgs(1),
	Run: neovim,
}

func ConfigNeovimCmd(rootCmd *cobra.Command) {
	neovimCmd.Flags().BoolP("install", "i", false, "Install Neovim.")
	neovimCmd.Flags().Bool("uninstall", false, "Uninstall Neovim.")
	neovimCmd.Flags().BoolP("config", "c", false, "Configure Neovim.")
	neovimCmd.Flags().Bool("brew", false, "Install Neovim using Homebrew.")
	neovimCmd.Flags().Bool("no-backup", false, "Do not backup existing configuration files.")
	neovimCmd.Flags().Bool("copy", false, "Make copies (instead of symbolic links) of configuration files.")
	neovimCmd.Flags().BoolP("yes", "y", false, "Automatically yes to prompt questions.")
	rootCmd.AddCommand(neovimCmd)
}
