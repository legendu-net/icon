package dev

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"legendu.net/icon/utils"
)

const (
	gitBugBinaryName    = "git-bug"
	defaultGitBugRepo   = "https://github.com/legendu-net/git-bug.git"
	defaultGitBugBinDir = "/usr/local/bin"
	gitBugBuildLDFlags  = "-s -w"
)

var (
	// Package-level seams for unit tests.
	gitBugLookPath   = exec.LookPath
	gitBugRunCmd     = defaultGitBugRunCmd
	gitBugInstallBin = defaultGitBugInstallBin
	gitBugRemove     = utils.RemoveAll
)

func defaultGitBugRunCmd(name string, args ...string) error {
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runWithOptionalSudo(prefix, name string, args ...string) error {
	if prefix != "" {
		fields := strings.Fields(prefix)
		allArgs := make([]string, 0, len(fields)+len(args))
		allArgs = append(allArgs, fields[1:]...)
		allArgs = append(allArgs, name)
		allArgs = append(allArgs, args...)
		return gitBugRunCmd(fields[0], allArgs...)
	}
	return gitBugRunCmd(name, args...)
}

func defaultGitBugInstallBin(srcBin, absBinDir, dstBin string) error {
	prefix := utils.GetCommandPrefix(false, map[string]uint32{
		absBinDir: unix.R_OK | unix.W_OK | unix.X_OK,
		dstBin:    unix.R_OK | unix.W_OK,
	})
	if err := runWithOptionalSudo(prefix, "mkdir", "-p", absBinDir); err != nil {
		return fmt.Errorf("creating destination directory %s: %w", absBinDir, err)
	}
	if err := runWithOptionalSudo(prefix, "install", "-m", "755", srcBin, dstBin); err != nil {
		return fmt.Errorf("installing %s to %s: %w", srcBin, dstBin, err)
	}
	return nil
}

func resolveGitBugBinDir(binDir string) (string, error) {
	binDir = strings.TrimSpace(binDir)
	if binDir == "" {
		return "", errors.New("git-bug bin-dir cannot be empty")
	}
	absDir, err := filepath.Abs(utils.NormalizePath(binDir))
	if err != nil {
		return "", fmt.Errorf("resolving bin-dir %s: %w", binDir, err)
	}
	return absDir, nil
}

func installGitBug(repo, branch, binDir string) error {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return errors.New("git-bug repository URL cannot be empty")
	}
	if strings.HasPrefix(repo, "-") {
		return fmt.Errorf("invalid git-bug repository URL %q: must not start with '-'", repo)
	}
	trimmedBranch := strings.TrimSpace(branch)
	if strings.HasPrefix(trimmedBranch, "-") {
		return fmt.Errorf("invalid git-bug branch %q: must not start with '-'", trimmedBranch)
	}
	absBinDir, err := resolveGitBugBinDir(binDir)
	if err != nil {
		return err
	}
	for _, tool := range []string{"git", "go"} {
		if _, lookErr := gitBugLookPath(tool); lookErr != nil {
			return fmt.Errorf("required command %q not found on PATH: %w", tool, lookErr)
		}
	}

	tmpDir, err := os.MkdirTemp("", "icon-git-bug-*")
	if err != nil {
		return fmt.Errorf("creating temp directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	srcDir := filepath.Join(tmpDir, "src")
	cloneArgs := []string{"clone", "--depth", "1"}
	if trimmedBranch != "" {
		cloneArgs = append(cloneArgs, "--branch", trimmedBranch)
	}
	cloneArgs = append(cloneArgs, "--", repo, srcDir)
	if err := gitBugRunCmd("git", cloneArgs...); err != nil {
		return fmt.Errorf("cloning %s: %w", repo, err)
	}

	builtBin := filepath.Join(tmpDir, gitBugBinaryName)
	buildArgs := []string{"build", "-C", srcDir, "-ldflags=" + gitBugBuildLDFlags, "-o", builtBin, "."}
	if err := gitBugRunCmd("go", buildArgs...); err != nil {
		return fmt.Errorf("building git-bug: %w", err)
	}

	dstBin := filepath.Join(absBinDir, gitBugBinaryName)
	if err := gitBugInstallBin(builtBin, absBinDir, dstBin); err != nil {
		return err
	}
	log.Printf("Installed %s to %s\n", gitBugBinaryName, dstBin)
	return nil
}

func uninstallGitBug(binDir string) error {
	absBinDir, err := resolveGitBugBinDir(binDir)
	if err != nil {
		return err
	}
	gitBugRemove(filepath.Join(absBinDir, gitBugBinaryName))
	return nil
}

func runGitBug(repo, branch, binDir string, installFlag, configFlag, uninstallFlag bool) error {
	if installFlag {
		if err := installGitBug(repo, branch, binDir); err != nil {
			return err
		}
	}
	if configFlag {
		log.Println("No git-bug configuration in icon-data yet; skipping --config.")
	}
	if uninstallFlag {
		if err := uninstallGitBug(binDir); err != nil {
			return err
		}
	}
	return nil
}

// Install and configure git-bug (customized legendu-net/git-bug build).
func gitBug(cmd *cobra.Command, _ []string) {
	err := runGitBug(
		utils.GetStringFlag(cmd, "repo"),
		utils.GetStringFlag(cmd, "branch"),
		utils.GetStringFlag(cmd, "bin-dir"),
		utils.GetBoolFlag(cmd, "install"),
		utils.GetBoolFlag(cmd, "config"),
		utils.GetBoolFlag(cmd, "uninstall"),
	)
	if err != nil {
		log.Fatal(err)
	}
}

func newGitBugCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "git-bug",
		Aliases: []string{"git_bug", "gitbug"},
		Short:   "Install and configure customized git-bug.",
		Run:     gitBug,
	}
	cmd.Flags().BoolP("install", "i", false, "Build and install customized git-bug from source.")
	cmd.Flags().BoolP("uninstall", "u", false, "Uninstall git-bug.")
	cmd.Flags().BoolP("config", "c", false, "Configure git-bug.")
	cmd.Flags().String("bin-dir", defaultGitBugBinDir, "Destination directory for the git-bug binary.")
	cmd.Flags().String("repo", defaultGitBugRepo, "Git repository URL to build git-bug from.")
	cmd.Flags().String("branch", "", "Optional git branch or tag to clone.")
	return cmd
}

// ConfigGitBugCmd registers the git-bug subcommand and its flags.
func ConfigGitBugCmd(rootCmd *cobra.Command) {
	rootCmd.AddCommand(newGitBugCmd())
}
