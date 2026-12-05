package dev

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

func stubGitBugEnv(t *testing.T) {
	t.Helper()
	origLook := gitBugLookPath
	origRun := gitBugRunCmd
	origInstall := gitBugInstallBin
	origRemove := gitBugRemove
	t.Cleanup(func() {
		gitBugLookPath = origLook
		gitBugRunCmd = origRun
		gitBugInstallBin = origInstall
		gitBugRemove = origRemove
	})
}

func TestConfigGitBugCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigGitBugCmd(root)

	cmd, _, err := root.Find([]string{"git-bug"})
	if err != nil {
		t.Fatalf("expected git-bug command to be registered: %v", err)
	}
	if cmd.Name() != "git-bug" {
		t.Fatalf("expected command name git-bug, got %q", cmd.Name())
	}
	for _, alias := range []string{"git_bug", "gitbug"} {
		if !slices.Contains(cmd.Aliases, alias) {
			t.Fatalf("expected alias %q in %v", alias, cmd.Aliases)
		}
	}
	for _, flagName := range []string{"install", "uninstall", "config", "bin-dir", "repo", "branch"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
}

func TestInstallGitBug_DefaultBranch(t *testing.T) {
	stubGitBugEnv(t)

	gitBugLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }

	var commands [][]string
	gitBugRunCmd = func(name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		return nil
	}
	var installedSrc, installedDir, installedDst string
	gitBugInstallBin = func(src, dir, dst string) error {
		installedSrc, installedDir, installedDst = src, dir, dst
		return nil
	}

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := installGitBug(defaultGitBugRepo, "", binDir); err != nil {
		t.Fatalf("installGitBug default branch failed: %v", err)
	}

	if len(commands) != 2 {
		t.Fatalf("expected 2 commands, got %d: %v", len(commands), commands)
	}
	wantClonePrefix := []string{"git", "clone", "--depth", "1", "--", defaultGitBugRepo}
	if len(commands[0]) != 7 || !slices.Equal(commands[0][:6], wantClonePrefix) {
		t.Fatalf("unexpected git clone args: %v", commands[0])
	}
	srcDir := commands[0][6]
	wantBuildPrefix := []string{"go", "build", "-C", srcDir, "-ldflags=-s -w", "-o"}
	if len(commands[1]) != 8 || !slices.Equal(commands[1][:6], wantBuildPrefix) || commands[1][7] != "." {
		t.Fatalf("unexpected go build args: %v", commands[1])
	}
	wantDst := filepath.Join(binDir, gitBugBinaryName)
	if installedSrc != commands[1][6] || installedDir != binDir || installedDst != wantDst {
		t.Fatalf("installBin(%q, %q, %q), want (%q, %q, %q)",
			installedSrc, installedDir, installedDst, commands[1][6], binDir, wantDst)
	}
}

func TestInstallGitBug_CustomBranch(t *testing.T) {
	stubGitBugEnv(t)

	gitBugLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }

	var commands [][]string
	gitBugRunCmd = func(name string, args ...string) error {
		commands = append(commands, append([]string{name}, args...))
		return nil
	}
	gitBugInstallBin = func(_, _, _ string) error { return nil }

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := installGitBug(defaultGitBugRepo, "custom-branch", binDir); err != nil {
		t.Fatalf("installGitBug custom branch failed: %v", err)
	}

	wantClonePrefix := []string{"git", "clone", "--depth", "1", "--branch", "custom-branch", "--", defaultGitBugRepo}
	if len(commands) != 2 || len(commands[0]) != 9 || !slices.Equal(commands[0][:8], wantClonePrefix) {
		t.Fatalf("unexpected git clone args: %v", commands)
	}
}

func TestInstallGitBug_ValidationAndErrors(t *testing.T) {
	stubGitBugEnv(t)

	if err := installGitBug("  ", "", "/usr/local/bin"); err == nil {
		t.Fatalf("expected error for empty repo")
	}
	if err := installGitBug("--upload-pack=evil", "", "/usr/local/bin"); err == nil {
		t.Fatalf("expected error for flag-like repo")
	}
	if err := installGitBug(defaultGitBugRepo, "--evil", "/usr/local/bin"); err == nil {
		t.Fatalf("expected error for flag-like branch")
	}
	if err := installGitBug(defaultGitBugRepo, "", "   "); err == nil {
		t.Fatalf("expected error for empty binDir")
	}

	// Missing git or go from PATH.
	for _, missing := range []string{"git", "go"} {
		gitBugLookPath = func(file string) (string, error) {
			if file == missing {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + file, nil
		}
		if err := installGitBug(defaultGitBugRepo, "", t.TempDir()); err == nil {
			t.Fatalf("expected error when %s is missing from PATH", missing)
		}
	}

	// Command failures skip binary installation.
	gitBugLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }
	installCalled := false
	gitBugInstallBin = func(_, _, _ string) error {
		installCalled = true
		return nil
	}
	for _, failCmd := range []string{"git", "go"} {
		gitBugRunCmd = func(name string, _ ...string) error {
			if name == failCmd {
				return errors.New("command failed")
			}
			return nil
		}
		if err := installGitBug(defaultGitBugRepo, "", t.TempDir()); err == nil {
			t.Fatalf("expected error when %s fails", failCmd)
		}
		if installCalled {
			t.Fatalf("expected installBin skipped when %s fails", failCmd)
		}
	}
}

func TestResolveGitBugBinDir_TrimmedHome(t *testing.T) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	got, err := resolveGitBugBinDir("  ~/.local/bin  ")
	want := filepath.Join(homeDir, ".local", "bin")
	if err != nil || got != want {
		t.Fatalf("resolveGitBugBinDir trimmed = (%q, %v), want (%q, nil)", got, err, want)
	}
}

func TestRunGitBugAndUninstall(t *testing.T) {
	stubGitBugEnv(t)

	gitBugLookPath = func(file string) (string, error) { return "/usr/bin/" + file, nil }
	gitBugRunCmd = func(_ string, _ ...string) error { return nil }
	installed := false
	gitBugInstallBin = func(_, _, _ string) error {
		installed = true
		return nil
	}
	var removed string
	gitBugRemove = func(path string) { removed = path }

	binDir := filepath.Join(t.TempDir(), "bin")
	if err := runGitBug(defaultGitBugRepo, "", binDir, true, true, true); err != nil {
		t.Fatalf("runGitBug failed: %v", err)
	}
	if !installed {
		t.Fatalf("expected install step to run")
	}
	want := filepath.Join(binDir, gitBugBinaryName)
	if removed != want {
		t.Fatalf("RemoveAll(%q), want %q", removed, want)
	}

	if err := uninstallGitBug("   "); err == nil {
		t.Fatalf("expected error for empty binDir in uninstallGitBug")
	}
}
