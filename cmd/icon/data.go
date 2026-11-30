package icon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	"legendu.net/icon/utils"
)

const GitURL = "https://github.com/legendu-net/icon-data.git"

type repoConfig struct {
	URL    string `yaml:"url"`
	Branch string `yaml:"branch"`
}

func isWithinBase(baseDir, path string, allowEqual bool) bool {
	rel, err := filepath.Rel(baseDir, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return allowEqual
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveSubRepoTarget(baseDir, name string, cfg repoConfig) (string, error) {
	if name == "" || filepath.IsAbs(name) {
		return "", fmt.Errorf("invalid repo target path %q", name)
	}
	dst := filepath.Join(baseDir, name)
	if !isWithinBase(baseDir, dst, false) {
		return "", fmt.Errorf("repo target path %q escapes %s", name, baseDir)
	}

	ancestor := dst
	for {
		_, statErr := os.Lstat(ancestor)
		if statErr == nil {
			break
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", fmt.Errorf("checking repo target path %q: %w", name, statErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		ancestor = parent
	}
	resolvedAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", fmt.Errorf("resolving repo target path %q: %w", name, err)
	}
	if !isWithinBase(baseDir, resolvedAncestor, true) {
		return "", fmt.Errorf("repo target path %q escapes %s via symlink", name, baseDir)
	}

	url := strings.TrimSpace(cfg.URL)
	if url == "" {
		return "", fmt.Errorf("repo %q is missing a url", name)
	}
	if strings.HasPrefix(url, "-") {
		return "", fmt.Errorf("repo %q has invalid url %q", name, cfg.URL)
	}
	if strings.HasPrefix(strings.TrimSpace(cfg.Branch), "-") {
		return "", fmt.Errorf("repo %q has invalid branch %q", name, cfg.Branch)
	}
	return dst, nil
}

func cloneSubRepos(dir string) error {
	baseDir := filepath.Clean(utils.NormalizePath(dir))
	manifestPath := filepath.Join(baseDir, "repos.yaml")
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading %s: %w", manifestPath, err)
	}

	resolvedBaseDir, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", baseDir, err)
	}

	var repos map[string]repoConfig
	if err := yaml.Unmarshal(content, &repos); err != nil {
		return fmt.Errorf("parsing %s: %w", manifestPath, err)
	}

	names := make([]string, 0, len(repos))
	for name := range repos {
		names = append(names, name)
	}
	slices.Sort(names)

	targets := make([]string, len(names))
	seen := make(map[string]struct{}, len(names))
	for i, name := range names {
		dst, resolveErr := resolveSubRepoTarget(resolvedBaseDir, name, repos[name])
		if resolveErr != nil {
			return resolveErr
		}
		if _, exists := seen[dst]; exists {
			return fmt.Errorf("duplicate repo target path %q", name)
		}
		seen[dst] = struct{}{}
		targets[i] = dst
	}

	for i, name := range names {
		cfg := repos[name]
		args := []string{"clone"}
		if branch := strings.TrimSpace(cfg.Branch); branch != "" {
			args = append(args, "--branch", branch)
		}
		args = append(args, "--", strings.TrimSpace(cfg.URL), targets[i])
		fmt.Println()
		cmd := exec.CommandContext(context.Background(), "git", args...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("cloning %s (%s): %w", name, cfg.URL, err)
		}
	}
	return nil
}

func FetchConfigData(force bool, gitURL string) {
	if gitURL == "" {
		gitURL = GitURL
	}

	dir := "~/.config/icon-data"
	if !force && utils.ExistsDir(dir+"/.git") {
		fmt.Printf("Using existing data in %s.\n", dir)
		return
	}

	utils.Backup(dir, "")
	utils.MkdirAll(dir, "700")

	command := utils.Format(`git clone {gitUrl} {dir}`, map[string]string{
		"gitUrl": gitURL,
		"dir":    dir,
	})
	fmt.Println()
	utils.RunCmd(command)
	if err := cloneSubRepos(dir); err != nil {
		log.Fatalf("Failed to clone sub-repos from repos.yaml: %v", err)
	}
	fmt.Printf("Data for icon has been pulled into %s.\n", dir)

	sshConfig := filepath.Join(dir, "ssh", "client", "config")
	if utils.ExistsFile(sshConfig) {
		utils.Chmod600(sshConfig)
	}
}

// Pull data for icon from GitHub into ~/.config/icon-data.
func data(cmd *cobra.Command, _ []string) {
	FetchConfigData(utils.GetBoolFlag(cmd, "force"), utils.GetStringFlag(cmd, "git-url"))
}

var dataCmd = &cobra.Command{
	Use:     "data",
	Aliases: []string{"d"},
	Short:   "Pull data for icon from GitHub into ~/.config/icon-data.",
	Run:     data,
}

func ConfigDataCmd(rootCmd *cobra.Command) {
	dataCmd.Flags().StringP("git-url", "g", GitURL, "The Git repo URL for icon-data.")
	dataCmd.Flags().Bool("force", false, "Force pulling data if it alreay exists.")
	rootCmd.AddCommand(dataCmd)
}
