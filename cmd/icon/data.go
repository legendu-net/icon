package icon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	"legendu.net/icon/utils"
)

const (
	GitURL                     = "https://github.com/legendu-net/icon-data.git"
	defaultDataDir             = "~/.config/icon-data"
	dirPerm                    = 0o700
	ownerWriteBit  fs.FileMode = 0o200
	allWriteBits   fs.FileMode = 0o222
)

// ErrRepoNotFound is returned when a requested repo name is not present in repos.yaml.
var ErrRepoNotFound = errors.New("repo not found in repos.yaml")

type repoConfig struct {
	URL    string `yaml:"url"`
	Branch string `yaml:"branch"`
	Dest   string `yaml:"dest"`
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

func resolveWithinRoot(root, dst, label string) (string, error) {
	ancestor := dst
	for {
		_, statErr := os.Lstat(ancestor)
		if statErr == nil {
			break
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return "", fmt.Errorf("checking repo target path %q: %w", label, statErr)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		ancestor = parent
	}
	resolvedAncestor, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", fmt.Errorf("resolving repo target path %q: %w", label, err)
	}
	relFromAncestor, err := filepath.Rel(ancestor, dst)
	if err != nil {
		return "", fmt.Errorf("resolving repo target path %q: %w", label, err)
	}
	resolvedDst := filepath.Join(resolvedAncestor, relFromAncestor)
	if !isWithinBase(root, resolvedDst, false) {
		return "", fmt.Errorf("repo target path %q escapes %s", label, root)
	}
	return resolvedDst, nil
}

func validateRepoURLAndBranch(name string, cfg repoConfig) error {
	repoURL := strings.TrimSpace(cfg.URL)
	if repoURL == "" {
		return fmt.Errorf("repo %q is missing a url", name)
	}
	if strings.HasPrefix(repoURL, "-") {
		return fmt.Errorf("repo %q has invalid url %q", name, cfg.URL)
	}
	if strings.HasPrefix(strings.TrimSpace(cfg.Branch), "-") {
		return fmt.Errorf("repo %q has invalid branch %q", name, cfg.Branch)
	}
	return nil
}

func resolveSubRepoTarget(baseDir, name string, cfg repoConfig) (string, error) {
	if name == "" {
		return "", fmt.Errorf("invalid repo target path %q", name)
	}
	if err := validateRepoURLAndBranch(name, cfg); err != nil {
		return "", err
	}

	dest := strings.TrimSpace(cfg.Dest)
	if dest == "" {
		if filepath.IsAbs(name) {
			return "", fmt.Errorf("invalid repo target path %q", name)
		}
		dst := filepath.Join(baseDir, name)
		if !isWithinBase(baseDir, dst, false) {
			return "", fmt.Errorf("repo target path %q escapes %s", name, baseDir)
		}
		return resolveWithinRoot(baseDir, dst, name)
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}
	resolvedHome, err := filepath.EvalSymlinks(homeDir)
	if err != nil {
		return "", fmt.Errorf("resolving home directory %s: %w", homeDir, err)
	}
	dst := filepath.Clean(utils.NormalizePath(dest))
	if !filepath.IsAbs(dst) {
		return "", fmt.Errorf("repo %q dest %q must be an absolute path or start with ~/", name, cfg.Dest)
	}
	resolvedDst, err := resolveWithinRoot(resolvedHome, dst, cfg.Dest)
	if err != nil {
		return "", err
	}
	if isWithinBase(resolvedDst, baseDir, true) {
		return "", fmt.Errorf("repo %q dest %q must not equal or contain %s", name, cfg.Dest, baseDir)
	}
	return resolvedDst, nil
}

func runGitCmd(args ...string) error {
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func cloneRepoFresh(repoURL, branch, dst string, privateDir bool) error {
	if privateDir {
		if err := os.MkdirAll(dst, dirPerm); err != nil {
			return fmt.Errorf("creating directory %s: %w", dst, err)
		}
	} else if err := os.MkdirAll(filepath.Dir(dst), dirPerm); err != nil {
		return fmt.Errorf("creating parent directory for %s: %w", dst, err)
	}
	args := []string{"clone"}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--", repoURL, dst)
	fmt.Println()
	return runGitCmd(args...)
}

// canonicalRepoURL normalizes SSH and HTTPS URLs pointing to the same remote repository
// (e.g. git@github.com:org/repo.git and https://github.com/org/repo) to a comparable key,
// so in-place sync does not overwrite a user's SSH remote with HTTPS.
// Local filesystem paths are returned cleaned as-is.
func canonicalRepoURL(raw string) string {
	s := strings.TrimSpace(raw)
	if !strings.Contains(s, "://") {
		if colon := strings.IndexByte(s, ':'); colon > 0 && !strings.ContainsAny(s[:colon], `/\`) {
			host := s[:colon]
			if at := strings.LastIndexByte(host, '@'); at >= 0 {
				host = host[at+1:]
			}
			repoPath := strings.TrimPrefix(s[colon+1:], "/")
			repoPath = strings.TrimSuffix(strings.TrimSuffix(repoPath, "/"), ".git")
			return strings.ToLower(host) + "/" + repoPath
		}
		return filepath.Clean(s)
	}
	parsed, err := url.Parse(s)
	if err != nil || parsed.Hostname() == "" {
		return s
	}
	repoPath := strings.TrimPrefix(parsed.Path, "/")
	repoPath = strings.TrimSuffix(strings.TrimSuffix(repoPath, "/"), ".git")
	return strings.ToLower(parsed.Hostname()) + "/" + repoPath
}

func syncExistingRepo(repoURL, branch, dst string) error {
	out, err := exec.CommandContext(context.Background(), "git", "-C", dst, "remote", "get-url", "origin").Output()
	if err != nil {
		return fmt.Errorf("getting origin remote URL for %s: %w", dst, err)
	}
	currentURL := strings.TrimSpace(string(out))
	if canonicalRepoURL(currentURL) != canonicalRepoURL(repoURL) {
		if err = runGitCmd("-C", dst, "remote", "set-url", "origin", repoURL); err != nil {
			return fmt.Errorf("updating origin remote URL for %s: %w", dst, err)
		}
	}

	fmt.Println()
	if branch != "" {
		refspec := fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", branch, branch)
		if err = runGitCmd("-C", dst, "fetch", "origin", refspec); err != nil {
			return fmt.Errorf("fetching branch %s in %s: %w", branch, dst, err)
		}
		if err = runGitCmd("-C", dst, "checkout", "-B", branch, "origin/"+branch); err != nil {
			return fmt.Errorf("checking out branch %s in %s: %w", branch, dst, err)
		}
		return nil
	}

	if err = runGitCmd("-C", dst, "fetch", "origin"); err != nil {
		return fmt.Errorf("fetching origin in %s: %w", dst, err)
	}
	if err = runGitCmd("-C", dst, "remote", "set-head", "origin", "-a"); err != nil {
		return fmt.Errorf("updating origin/HEAD in %s: %w", dst, err)
	}
	if err = runGitCmd("-C", dst, "reset", "--hard", "origin/HEAD"); err != nil {
		return fmt.Errorf("resetting %s to origin/HEAD: %w", dst, err)
	}
	return nil
}

// SetTreeWritable recursively adds owner write permission (0200) to directories
// top-down (before descending) and to regular files under root. Symlinks are skipped
// so their targets are never modified. A missing root returns nil.
func SetTreeWritable(root string) error {
	root = utils.NormalizePath(root)
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", root, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() && info.Mode().Perm()&ownerWriteBit == 0 {
			if err = os.Chmod(root, info.Mode().Perm()|ownerWriteBit); err != nil {
				return fmt.Errorf("making %s writable: %w", root, err)
			}
		}
		return nil
	}

	if info.Mode().Perm()&ownerWriteBit == 0 {
		if err = os.Chmod(root, info.Mode().Perm()|ownerWriteBit); err != nil {
			return fmt.Errorf("making directory %s writable: %w", root, err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("reading %s: %w", root, err)
	}
	for _, entry := range entries {
		if childErr := SetTreeWritable(filepath.Join(root, entry.Name())); childErr != nil {
			return childErr
		}
	}
	return nil
}

// SetTreeReadOnly recursively strips all write permissions (0222) from regular files
// and directories bottom-up under root. Symlinks are skipped so their targets are
// never modified. A missing root returns nil.
func SetTreeReadOnly(root string) error {
	root = utils.NormalizePath(root)
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("stat %s: %w", root, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() && info.Mode().Perm()&allWriteBits != 0 {
			if err = os.Chmod(root, info.Mode().Perm()&^allWriteBits); err != nil {
				return fmt.Errorf("making %s read-only: %w", root, err)
			}
		}
		return nil
	}

	entries, err := os.ReadDir(root)
	if err != nil {
		return fmt.Errorf("reading %s: %w", root, err)
	}
	for _, entry := range entries {
		if childErr := SetTreeReadOnly(filepath.Join(root, entry.Name())); childErr != nil {
			return childErr
		}
	}
	if info.Mode().Perm()&allWriteBits != 0 {
		if err = os.Chmod(root, info.Mode().Perm()&^allWriteBits); err != nil {
			return fmt.Errorf("making directory %s read-only: %w", root, err)
		}
	}
	return nil
}

func hasReadOnlyEntry(root string) (bool, error) {
	info, err := os.Lstat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat %s: %w", root, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, nil
	}
	if (info.IsDir() || info.Mode().IsRegular()) && info.Mode().Perm()&ownerWriteBit == 0 {
		return true, nil
	}
	if !info.IsDir() {
		return false, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", root, err)
	}
	for _, entry := range entries {
		found, childErr := hasReadOnlyEntry(filepath.Join(root, entry.Name()))
		if childErr != nil || found {
			return found, childErr
		}
	}
	return false, nil
}

// ReadOnlySkillSubdirs returns the subdirectory names under a synced repo that
// are automatically unlocked before sync (when read-only) and re-locked afterward.
func ReadOnlySkillSubdirs() []string {
	return []string{"skills", "skills_proj"}
}

func unlockReadOnlyProtectedSubdirs(dst string) ([]string, error) {
	var locked []string
	for _, name := range ReadOnlySkillSubdirs() {
		sub := filepath.Join(dst, name)
		ro, err := hasReadOnlyEntry(sub)
		if err != nil {
			return locked, err
		}
		if !ro {
			continue
		}
		// Record sub before unlocking so a partial failure is still re-locked by the caller's defer.
		locked = append(locked, sub)
		if unlockErr := SetTreeWritable(sub); unlockErr != nil {
			return locked, unlockErr
		}
	}
	return locked, nil
}

// SyncRepo clones or updates a git repository at dst in place without running git clean.
// When force is true and dst exists, dst is backed up and cloned fresh.
func SyncRepo(repoURL, branch, dst string, force bool) error {
	return syncRepoWithMode(repoURL, branch, dst, force, false)
}

func syncRepoWithMode(repoURL, branch, dst string, force, privateDir bool) (retErr error) {
	repoURL = strings.TrimSpace(repoURL)
	branch = strings.TrimSpace(branch)
	if repoURL == "" || strings.HasPrefix(repoURL, "-") {
		return fmt.Errorf("invalid repo url %q", repoURL)
	}
	if strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid repo branch %q", branch)
	}
	dst = filepath.Clean(utils.NormalizePath(dst))

	_, statErr := os.Lstat(dst)
	if errors.Is(statErr, os.ErrNotExist) {
		return cloneRepoFresh(repoURL, branch, dst, privateDir)
	}
	if statErr != nil {
		return fmt.Errorf("checking %s: %w", dst, statErr)
	}

	if !force {
		if _, gitErr := os.Stat(filepath.Join(dst, ".git")); gitErr != nil {
			if errors.Is(gitErr, os.ErrNotExist) {
				return fmt.Errorf(
					"%s already exists and is not a git repository; pass --force to back it up and clone fresh, or migrate it manually",
					dst,
				)
			}
			return fmt.Errorf("checking git directory in %s: %w", dst, gitErr)
		}
	}

	// Unlock any read-only protected subdirs (all-or-nothing per subdir) before mutating dst:
	// on --force this ensures the moved backup stays writable so PruneBackups can later remove it,
	// and the defer below re-locks the freshly cloned or in-place updated subdirs afterward.
	lockedDirs, unlockErr := unlockReadOnlyProtectedSubdirs(dst)
	defer func() {
		for _, sub := range lockedDirs {
			if lockErr := SetTreeReadOnly(sub); lockErr != nil && retErr == nil {
				retErr = lockErr
			}
		}
	}()
	if unlockErr != nil {
		return unlockErr
	}

	if force {
		utils.Backup(dst, "")
		return cloneRepoFresh(repoURL, branch, dst, privateDir)
	}

	return syncExistingRepo(repoURL, branch, dst)
}

func selectRepoNames(repos map[string]repoConfig, filterNames []string) ([]string, error) {
	if len(filterNames) == 0 {
		names := make([]string, 0, len(repos))
		for name := range repos {
			names = append(names, name)
		}
		slices.Sort(names)
		return names, nil
	}

	names := make([]string, 0, len(filterNames))
	seen := make(map[string]struct{}, len(filterNames))
	for _, name := range filterNames {
		if _, ok := repos[name]; !ok {
			return nil, fmt.Errorf("%w: %s", ErrRepoNotFound, name)
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names, nil
}

func loadReposManifest(dir string) (resolvedBaseDir string, repos map[string]repoConfig, err error) {
	baseDir := filepath.Clean(utils.NormalizePath(dir))
	manifestPath := filepath.Join(baseDir, "repos.yaml")
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, err
		}
		return "", nil, fmt.Errorf("reading %s: %w", manifestPath, err)
	}

	resolvedBaseDir, err = filepath.EvalSymlinks(baseDir)
	if err != nil {
		return "", nil, fmt.Errorf("resolving %s: %w", baseDir, err)
	}

	if err = yaml.Unmarshal(content, &repos); err != nil {
		return "", nil, fmt.Errorf("parsing %s: %w", manifestPath, err)
	}
	return resolvedBaseDir, repos, nil
}

func syncSubRepos(dir string, force bool, filterNames []string) ([]string, error) {
	resolvedBaseDir, repos, err := loadReposManifest(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if len(filterNames) > 0 {
				return nil, fmt.Errorf("%w: %s", ErrRepoNotFound, filterNames[0])
			}
			return nil, nil
		}
		return nil, err
	}

	names, err := selectRepoNames(repos, filterNames)
	if err != nil {
		return nil, err
	}

	targets := make([]string, len(names))
	for i, name := range names {
		dst, resolveErr := resolveSubRepoTarget(resolvedBaseDir, name, repos[name])
		if resolveErr != nil {
			return nil, resolveErr
		}
		for j := range i {
			if isWithinBase(targets[j], dst, true) || isWithinBase(dst, targets[j], true) {
				return nil, fmt.Errorf("overlapping repo target paths for %q and %q", names[j], name)
			}
		}
		targets[i] = dst
	}

	var syncErrs []error
	for i, name := range names {
		cfg := repos[name]
		if err = SyncRepo(cfg.URL, cfg.Branch, targets[i], force); err != nil {
			syncErrs = append(syncErrs, fmt.Errorf("syncing %s (%s): %w", name, cfg.URL, err))
		}
	}
	if len(syncErrs) > 0 {
		return nil, errors.Join(syncErrs...)
	}
	return targets, nil
}

// SyncNamedRepo syncs a single named repository entry from ~/.config/icon-data/repos.yaml
// and returns the resolved destination path.
func SyncNamedRepo(name string, force bool) (string, error) {
	targets, err := syncSubRepos(defaultDataDir, force, []string{name})
	if err != nil {
		return "", err
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("%w: %s", ErrRepoNotFound, name)
	}
	return targets[0], nil
}

func ensureNamedRepo(dir, name string) (string, error) {
	resolvedBaseDir, repos, err := loadReposManifest(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrRepoNotFound, name)
		}
		return "", err
	}
	cfg, ok := repos[name]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrRepoNotFound, name)
	}
	target, err := resolveSubRepoTarget(resolvedBaseDir, name, cfg)
	if err != nil {
		return "", err
	}
	if _, gitErr := os.Stat(filepath.Join(target, ".git")); gitErr == nil {
		return target, nil
	} else if !errors.Is(gitErr, os.ErrNotExist) {
		return "", fmt.Errorf("checking git directory in %s: %w", target, gitErr)
	}
	if err = SyncRepo(cfg.URL, cfg.Branch, target, false); err != nil {
		return "", fmt.Errorf("syncing %s (%s): %w", name, cfg.URL, err)
	}
	return target, nil
}

// EnsureNamedRepo resolves the target path for a named repository in
// ~/.config/icon-data/repos.yaml. If <target>/.git already exists, it returns
// the target path without hitting the network; otherwise it syncs just that
// named repository.
func EnsureNamedRepo(name string) (string, error) {
	return ensureNamedRepo(defaultDataDir, name)
}

func chmodSSHConfig(dir string) {
	sshConfig := filepath.Join(dir, "ssh", "client", "config")
	if utils.ExistsFile(sshConfig) {
		utils.Chmod600(sshConfig)
	}
}

func syncParentConfigData(dir, gitURL string, force bool) error {
	if gitURL == "" {
		gitURL = GitURL
	}
	if err := syncRepoWithMode(gitURL, "", dir, force, true); err != nil {
		return err
	}
	if err := os.Chmod(utils.NormalizePath(dir), dirPerm); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", dir, err)
	}
	chmodSSHConfig(dir)
	return nil
}

func syncConfigData(dir, gitURL string, parentForce, subForce bool, names []string) error {
	if err := syncParentConfigData(dir, gitURL, parentForce); err != nil {
		if subForce && !parentForce {
			return fmt.Errorf("syncing icon-data (run `icon data --force` without repo names to re-clone %s): %w", dir, err)
		}
		return fmt.Errorf("syncing icon-data: %w", err)
	}
	if _, err := syncSubRepos(dir, subForce, names); err != nil {
		return fmt.Errorf("syncing sub-repos from repos.yaml: %w", err)
	}
	fmt.Printf("Data for icon has been synced into %s.\n", dir)
	return nil
}

func fetchConfigData(dir string, force bool, gitURL string) error {
	if !force && utils.ExistsDir(filepath.Join(dir, ".git")) {
		fmt.Printf("Using existing data in %s.\n", dir)
		return nil
	}
	parentForce := force || utils.ExistsPath(dir)
	if err := syncParentConfigData(dir, gitURL, parentForce); err != nil {
		return fmt.Errorf("syncing icon-data: %w", err)
	}
	fmt.Printf("Data for icon has been synced into %s.\n", dir)
	return nil
}

// FetchConfigData ensures the parent icon-data repository is present at
// ~/.config/icon-data without syncing sub-repos listed in repos.yaml.
func FetchConfigData(force bool, gitURL string) {
	if err := fetchConfigData(defaultDataDir, force, gitURL); err != nil {
		log.Fatalf("Failed to sync icon data: %v", err)
	}
}

// Pull or sync data for icon from GitHub into ~/.config/icon-data.
func data(cmd *cobra.Command, args []string) {
	force := utils.GetBoolFlag(cmd, "force")
	// When specific repo names are given with --force, only force-reclone those sub-repos
	// so other in-tree sub-repos under ~/.config/icon-data are not wiped out.
	parentForce := force && len(args) == 0
	if err := syncConfigData(defaultDataDir, utils.GetStringFlag(cmd, "git-url"), parentForce, force, args); err != nil {
		log.Fatalf("Failed to sync icon data: %v", err)
	}
}

var dataCmd = &cobra.Command{
	Use:     "data [name...]",
	Aliases: []string{"d"},
	Short:   "Pull or sync data for icon from GitHub into ~/.config/icon-data.",
	Run:     data,
}

func ConfigDataCmd(rootCmd *cobra.Command) {
	dataCmd.Flags().StringP("git-url", "g", GitURL, "The Git repo URL for icon-data.")
	dataCmd.Flags().Bool("force", false, "Force backing up and cloning fresh if data already exists.")
	rootCmd.AddCommand(dataCmd)
}
