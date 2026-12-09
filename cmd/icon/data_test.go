package icon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"legendu.net/icon/utils"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return string(out)
}

func createTempGitRepo(t *testing.T, defaultBranch, extraBranch string) string {
	t.Helper()
	repoDir := filepath.Join(t.TempDir(), "src-repo")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", repoDir, err)
	}
	runGit(t, repoDir, "init", "-b", defaultBranch)
	if err := os.WriteFile(filepath.Join(repoDir, "branch.txt"), []byte(defaultBranch+"\n"), 0o600); err != nil {
		t.Fatalf("write branch.txt: %v", err)
	}
	runGit(t, repoDir, "add", "branch.txt")
	runGit(t, repoDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "initial commit")

	if extraBranch != "" {
		runGit(t, repoDir, "checkout", "-b", extraBranch)
		if err := os.WriteFile(filepath.Join(repoDir, "branch.txt"), []byte(extraBranch+"\n"), 0o600); err != nil {
			t.Fatalf("write branch.txt on %s: %v", extraBranch, err)
		}
		runGit(t, repoDir, "add", "branch.txt")
		runGit(t, repoDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "extra branch commit")
		runGit(t, repoDir, "checkout", defaultBranch)
	}
	return repoDir
}

// createBareRepoWithWorktree creates a local bare repository on branch "main" and a
// helper working tree that can push commits (including force-pushes) to the bare repository.
func createBareRepoWithWorktree(t *testing.T, initialContent string) (bareDir, workDir string) {
	t.Helper()
	const branch = "main"
	root := t.TempDir()
	bareDir = filepath.Join(root, "remote.git")
	workDir = filepath.Join(root, "work")

	runGit(t, root, "init", "--bare", "-b", branch, bareDir)
	runGit(t, root, "clone", bareDir, workDir)
	runGit(t, workDir, "checkout", "-B", branch)
	if err := os.WriteFile(filepath.Join(workDir, ".gitignore"), []byte(".skill-lock.json\n"), 0o600); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "content.txt"), []byte(initialContent+"\n"), 0o600); err != nil {
		t.Fatalf("write content.txt: %v", err)
	}
	runGit(t, workDir, "add", ".gitignore", "content.txt")
	runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "initial")
	runGit(t, workDir, "push", "-u", "origin", branch)
	return bareDir, workDir
}

func TestSyncSubRepos_MissingManifest(t *testing.T) {
	dir := t.TempDir()
	if _, err := syncSubRepos(dir, false, nil); err != nil {
		t.Fatalf("expected nil error when repos.yaml is missing, got: %v", err)
	}
	if _, err := syncSubRepos(dir, false, []string{"agents"}); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("expected ErrRepoNotFound when filtering with missing repos.yaml, got: %v", err)
	}
}

func TestSyncSubRepos_WithAndWithoutBranch(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	srcRepo := createTempGitRepo(t, "main", "feature")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`with_branch:
  url: %s
  branch: feature
  dest: ~/with_branch
default_branch:
  url: %s
  dest: ~/default_branch
`, srcRepo, srcRepo)

	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if _, err := syncSubRepos(baseDir, false, nil); err != nil {
		t.Fatalf("syncSubRepos failed: %v", err)
	}

	gotFeature, err := os.ReadFile(filepath.Join(fakeHome, "with_branch", "branch.txt"))
	if err != nil {
		t.Fatalf("read with_branch/branch.txt: %v", err)
	}
	if strings.TrimSpace(string(gotFeature)) != "feature" {
		t.Fatalf("expected feature branch content, got %q", string(gotFeature))
	}

	gotDefault, err := os.ReadFile(filepath.Join(fakeHome, "default_branch", "branch.txt"))
	if err != nil {
		t.Fatalf("read default_branch/branch.txt: %v", err)
	}
	if strings.TrimSpace(string(gotDefault)) != "main" {
		t.Fatalf("expected main branch content, got %q", string(gotDefault))
	}
}

func TestSyncSubRepos_ValidationErrors(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	cases := []struct {
		name     string
		manifest string
	}{
		{
			name: "empty URL",
			manifest: `fish:
  url: ""
  dest: ~/.config/fish
`,
		},
		{
			name: "URL starting with dash",
			manifest: `fish:
  url: --upload-pack=evil
  dest: ~/.config/fish
`,
		},
		{
			name: "branch starting with dash",
			manifest: `fish:
  url: https://example.com/repo.git
  branch: --evil
  dest: ~/.config/fish
`,
		},
		{
			name: "missing dest",
			manifest: `fish:
  url: https://example.com/repo.git
`,
		},
		{
			name: "blank dest",
			manifest: `fish:
  url: https://example.com/repo.git
  dest: "   "
`,
		},
		{
			name: "empty key",
			manifest: `"":
  url: https://example.com/repo.git
  dest: ~/.config/fish
`,
		},
		{
			name:     "malformed YAML",
			manifest: "fish:\n  url: [unterminated\n",
		},
		{
			name: "duplicate normalized target paths",
			manifest: `fish:
  url: https://example.com/repo1.git
  dest: ~/.config/fish
fish_dup:
  url: https://example.com/repo2.git
  dest: ~/.config/./fish
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "repos.yaml"), []byte(tc.manifest), 0o600); err != nil {
				t.Fatalf("write repos.yaml: %v", err)
			}
			if _, err := syncSubRepos(dir, false, nil); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestSyncSubRepos_NonExistentBranch(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	srcRepo := createTempGitRepo(t, "main", "")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`broken:
  url: %s
  branch: does-not-exist
  dest: ~/broken
`, srcRepo)
	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if _, err := syncSubRepos(baseDir, false, nil); err == nil {
		t.Fatalf("expected error when cloning non-existent branch, got nil")
	}
}

func TestSyncSubRepos_DestValidation(t *testing.T) {
	fakeHome := t.TempDir()
	outsideDir := t.TempDir()
	t.Setenv("HOME", fakeHome)

	if err := os.Symlink(outsideDir, filepath.Join(fakeHome, "escape-link")); err != nil {
		t.Fatalf("create escape symlink: %v", err)
	}
	if err := os.Symlink(fakeHome, filepath.Join(fakeHome, "home-link")); err != nil {
		t.Fatalf("create home symlink: %v", err)
	}

	srcRepo := createTempGitRepo(t, "main", "")

	// Valid dest strictly inside $HOME
	t.Run("valid tilde dest", func(t *testing.T) {
		baseDir := t.TempDir()
		manifest := fmt.Sprintf(`agents:
  url: %s
  branch: main
  dest: ~/.agents
`, srcRepo)
		if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("write repos.yaml: %v", err)
		}
		if _, err := syncSubRepos(baseDir, false, nil); err != nil {
			t.Fatalf("expected valid dest to succeed, got: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(fakeHome, ".agents", "branch.txt"))
		if err != nil {
			t.Fatalf("read synced dest file: %v", err)
		}
		if strings.TrimSpace(string(got)) != "main" {
			t.Fatalf("expected main, got %q", string(got))
		}
	})

	invalidCases := []struct {
		name string
		dest string
	}{
		{name: "empty dest", dest: ""},
		{name: "whitespace dest", dest: "   "},
		{name: "home itself tilde", dest: "~"},
		{name: "home itself abs", dest: fakeHome},
		{name: "outside home", dest: outsideDir},
		{name: "escape home via dotdot", dest: "~/../outside"},
		{name: "relative dest", dest: "relative/agents"},
		{name: "symlink escaping home", dest: "~/escape-link/agents"},
		{name: "symlink to home itself", dest: "~/home-link"},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			baseDir := t.TempDir()
			manifest := fmt.Sprintf(`agents:
  url: %s
  dest: %q
`, srcRepo, tc.dest)
			if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
				t.Fatalf("write repos.yaml: %v", err)
			}
			if _, err := syncSubRepos(baseDir, false, nil); err == nil {
				t.Fatalf("expected error for invalid dest %q, got nil", tc.dest)
			}
		})
	}
}

func TestSyncSubRepos_DestOverlapValidation(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	srcRepo := createTempGitRepo(t, "main", "")

	t.Run("dest inside, equals, or contains baseDir", func(t *testing.T) {
		baseDir := filepath.Join(fakeHome, ".config", "icon-data")
		if err := os.MkdirAll(baseDir, 0o700); err != nil {
			t.Fatalf("mkdir baseDir: %v", err)
		}
		if err := os.Symlink(baseDir, filepath.Join(fakeHome, "icon-data-link")); err != nil {
			t.Fatalf("create symlink to baseDir: %v", err)
		}
		for _, badDest := range []string{
			"~/.config/icon-data",
			"~/.config",
			"~/.config/icon-data/fish",
			"~/.config/icon-data/a/b",
			"~/icon-data-link/fish",
		} {
			manifest := fmt.Sprintf("agents:\n  url: %s\n  dest: %q\n", srcRepo, badDest)
			if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
				t.Fatalf("write repos.yaml: %v", err)
			}
			if _, err := syncSubRepos(baseDir, false, nil); err == nil {
				t.Fatalf("expected error when dest %q is inside/equals/contains baseDir", badDest)
			}
		}
	})

	t.Run("nested dest targets rejected", func(t *testing.T) {
		baseDir := t.TempDir()
		manifest := fmt.Sprintf(`parent:
  url: %s
  dest: ~/.agents
child:
  url: %s
  dest: ~/.agents/sub
`, srcRepo, srcRepo)
		if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
			t.Fatalf("write repos.yaml: %v", err)
		}
		if _, err := syncSubRepos(baseDir, false, nil); err == nil {
			t.Fatalf("expected error for nested dest targets, got nil")
		}
	})
}

func TestSyncRepo_InPlacePreservesUntrackedAndGitignored(t *testing.T) {
	for _, branch := range []string{"main", ""} {
		name := branch
		if name == "" {
			name = "default-branch"
		}
		t.Run(name, func(t *testing.T) {
			bareDir, workDir := createBareRepoWithWorktree(t, "v1")
			dst := filepath.Join(t.TempDir(), "agents")

			if err := SyncRepo(bareDir, branch, dst, false); err != nil {
				t.Fatalf("initial SyncRepo failed: %v", err)
			}

			// Create an untracked directory/file and a gitignored file.
			untrackedFile := filepath.Join(dst, "skills", "find-skills", "SKILL.md")
			if err := os.MkdirAll(filepath.Dir(untrackedFile), 0o700); err != nil {
				t.Fatalf("mkdir untracked: %v", err)
			}
			if err := os.WriteFile(untrackedFile, []byte("local skill\n"), 0o600); err != nil {
				t.Fatalf("write untracked file: %v", err)
			}
			ignoredFile := filepath.Join(dst, ".skill-lock.json")
			if err := os.WriteFile(ignoredFile, []byte(`{"locked":true}`), 0o600); err != nil {
				t.Fatalf("write ignored file: %v", err)
			}

			// Push a new commit upstream.
			if err := os.WriteFile(filepath.Join(workDir, "content.txt"), []byte("v2\n"), 0o600); err != nil {
				t.Fatalf("update content.txt: %v", err)
			}
			runGit(t, workDir, "add", "content.txt")
			runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "v2")
			runGit(t, workDir, "push", "origin", "main")

			if err := SyncRepo(bareDir, branch, dst, false); err != nil {
				t.Fatalf("in-place SyncRepo failed: %v", err)
			}

			got, err := os.ReadFile(filepath.Join(dst, "content.txt"))
			if err != nil {
				t.Fatalf("read content.txt: %v", err)
			}
			if strings.TrimSpace(string(got)) != "v2" {
				t.Fatalf("expected v2 after sync, got %q", string(got))
			}
			if _, err = os.Stat(untrackedFile); err != nil {
				t.Fatalf("untracked file should be preserved: %v", err)
			}
			if _, err = os.Stat(ignoredFile); err != nil {
				t.Fatalf("gitignored file should be preserved: %v", err)
			}
		})
	}
}

func TestSyncRepo_ForcePushHandling(t *testing.T) {
	bareDir, workDir := createBareRepoWithWorktree(t, "v1")
	dst := filepath.Join(t.TempDir(), "repo")

	if err := SyncRepo(bareDir, "main", dst, false); err != nil {
		t.Fatalf("initial SyncRepo failed: %v", err)
	}

	// Add untracked file to verify it survives force-push sync.
	untracked := filepath.Join(dst, "local.txt")
	if err := os.WriteFile(untracked, []byte("keep me\n"), 0o600); err != nil {
		t.Fatalf("write untracked: %v", err)
	}

	// Rewrite history and force-push upstream.
	if err := os.WriteFile(filepath.Join(workDir, "content.txt"), []byte("rewritten\n"), 0o600); err != nil {
		t.Fatalf("rewrite content.txt: %v", err)
	}
	runGit(t, workDir, "add", "content.txt")
	runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--amend", "-m", "rewritten")
	runGit(t, workDir, "push", "--force", "origin", "main")

	if err := SyncRepo(bareDir, "main", dst, false); err != nil {
		t.Fatalf("SyncRepo after force-push failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "content.txt"))
	if err != nil {
		t.Fatalf("read content.txt: %v", err)
	}
	if strings.TrimSpace(string(got)) != "rewritten" {
		t.Fatalf("expected rewritten content, got %q", string(got))
	}
	if _, err = os.Stat(untracked); err != nil {
		t.Fatalf("untracked file should be preserved after force-push sync: %v", err)
	}
}

func TestSyncRepo_RemoteURLUpdate(t *testing.T) {
	bareA, _ := createBareRepoWithWorktree(t, "from-A")
	bareB, _ := createBareRepoWithWorktree(t, "from-B")
	dst := filepath.Join(t.TempDir(), "repo")

	if err := SyncRepo(bareA, "main", dst, false); err != nil {
		t.Fatalf("initial SyncRepo from A failed: %v", err)
	}

	if err := SyncRepo(bareB, "main", dst, false); err != nil {
		t.Fatalf("SyncRepo with updated URL B failed: %v", err)
	}

	gotURL := strings.TrimSpace(runGit(t, dst, "remote", "get-url", "origin"))
	if gotURL != bareB {
		t.Fatalf("expected origin URL %q, got %q", bareB, gotURL)
	}
	gotContent, err := os.ReadFile(filepath.Join(dst, "content.txt"))
	if err != nil {
		t.Fatalf("read content.txt: %v", err)
	}
	if strings.TrimSpace(string(gotContent)) != "from-B" {
		t.Fatalf("expected from-B, got %q", string(gotContent))
	}
}

func TestSyncRepo_NonGitDirHandling(t *testing.T) {
	bareDir, _ := createBareRepoWithWorktree(t, "fresh")
	dst := filepath.Join(t.TempDir(), "existing-dir")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatalf("mkdir dst: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dst, "old.txt"), []byte("old\n"), 0o600); err != nil {
		t.Fatalf("write old.txt: %v", err)
	}

	err := SyncRepo(bareDir, "main", dst, false)
	if err == nil {
		t.Fatalf("expected error for non-git existing directory without force")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected error message to advise --force, got: %v", err)
	}

	if err = SyncRepo(bareDir, "main", dst, true); err != nil {
		t.Fatalf("expected SyncRepo with force=true to back up and clone fresh, got: %v", err)
	}

	gotContent, err := os.ReadFile(filepath.Join(dst, "content.txt"))
	if err != nil {
		t.Fatalf("read content.txt: %v", err)
	}
	if strings.TrimSpace(string(gotContent)) != "fresh" {
		t.Fatalf("expected fresh content, got %q", string(gotContent))
	}

	backups := utils.ListBackups(dst)
	if len(backups) != 1 {
		t.Fatalf("expected 1 backup of non-git dir, got %d (%v)", len(backups), backups)
	}
	if _, err = os.Stat(filepath.Join(backups[0], "old.txt")); err != nil {
		t.Fatalf("expected old.txt to be preserved in backup %s: %v", backups[0], err)
	}
}

func TestSyncSubRepos_NamedFiltering(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	repoA, _ := createBareRepoWithWorktree(t, "repo-a")
	repoB, _ := createBareRepoWithWorktree(t, "repo-b")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`alpha:
  url: %s
  branch: main
  dest: ~/alpha
beta:
  url: %s
  branch: main
  dest: ~/beta
`, repoA, repoB)
	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if _, err := syncSubRepos(baseDir, false, []string{"alpha"}); err != nil {
		t.Fatalf("syncSubRepos filtered failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, "alpha", "content.txt")); err != nil {
		t.Fatalf("expected alpha to be synced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, "beta")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected beta NOT to be synced when filtering for alpha, stat err=%v", err)
	}

	if _, err := syncSubRepos(baseDir, false, []string{"unknown"}); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("expected ErrRepoNotFound for unknown repo name, got: %v", err)
	}
}

func TestCanonicalRepoURL(t *testing.T) {
	if canonicalRepoURL("git@github.com:legendu-net/agents.git") != canonicalRepoURL("https://github.com/legendu-net/agents.git") {
		t.Fatalf("expected SSH and HTTPS URLs for same repo to match")
	}
	if canonicalRepoURL("ssh://git@github.com:22/legendu-net/agents") != canonicalRepoURL("https://GITHUB.COM/legendu-net/agents.git") {
		t.Fatalf("expected ssh:// with port and HTTPS URLs (case-insensitive host, optional .git) to match")
	}
	if canonicalRepoURL("https://github.com/orgA/agents.git") == canonicalRepoURL("https://github.com/orgB/agents.git") {
		t.Fatalf("expected different orgs to differ")
	}
}

func TestSyncRepo_RemoteURLUpdateDefaultBranchChanged(t *testing.T) {
	bareA, _ := createBareRepoWithWorktree(t, "from-main")
	repoB := createTempGitRepo(t, "trunk", "")
	dst := filepath.Join(t.TempDir(), "repo")

	if err := SyncRepo(bareA, "", dst, false); err != nil {
		t.Fatalf("initial SyncRepo from A failed: %v", err)
	}
	if err := SyncRepo(repoB, "", dst, false); err != nil {
		t.Fatalf("SyncRepo to repoB (different default branch) failed: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dst, "branch.txt"))
	if err != nil {
		t.Fatalf("read branch.txt: %v", err)
	}
	if strings.TrimSpace(string(got)) != "trunk" {
		t.Fatalf("expected trunk content after switching remote default branch, got %q", string(got))
	}
}

func TestSyncConfigData_ForceNamedPreservesSiblingsAndMode0700(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	parentBare, parentWork := createBareRepoWithWorktree(t, "parent")
	subA, _ := createBareRepoWithWorktree(t, "sub-a")
	subB, _ := createBareRepoWithWorktree(t, "sub-b")

	manifest := fmt.Sprintf(`alpha:
  url: %s
  branch: main
  dest: ~/alpha
beta:
  url: %s
  branch: main
  dest: ~/beta
`, subA, subB)
	if err := os.WriteFile(filepath.Join(parentWork, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	runGit(t, parentWork, "add", "repos.yaml")
	runGit(t, parentWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add repos.yaml")
	runGit(t, parentWork, "push", "origin", "main")

	dataDir := filepath.Join(fakeHome, ".config", "icon-data")
	if err := syncConfigData(dataDir, parentBare, false, false, nil); err != nil {
		t.Fatalf("initial syncConfigData failed: %v", err)
	}

	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat dataDir: %v", err)
	}
	if info.Mode().Perm() != dirPerm {
		t.Fatalf("expected mode %o on icon-data, got %o", dirPerm, info.Mode().Perm())
	}

	// Simulate `icon data --force alpha`: parentForce=false, subForce=true, names=["alpha"].
	if err = syncConfigData(dataDir, parentBare, false, true, []string{"alpha"}); err != nil {
		t.Fatalf("force-named syncConfigData failed: %v", err)
	}
	if _, err = os.Stat(filepath.Join(fakeHome, "alpha", "content.txt")); err != nil {
		t.Fatalf("expected alpha to exist after forced sync: %v", err)
	}
	if _, err = os.Stat(filepath.Join(fakeHome, "beta", "content.txt")); err != nil {
		t.Fatalf("expected sibling beta to be preserved after `icon data --force alpha`: %v", err)
	}
}

func TestSetTree_MissingPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if err := SetTreeReadOnly(missing); err != nil {
		t.Fatalf("SetTreeReadOnly on missing path failed: %v", err)
	}
	if err := SetTreeWritable(missing); err != nil {
		t.Fatalf("SetTreeWritable on missing path failed: %v", err)
	}
}

func assertTreeMode(t *testing.T, paths []string, readOnly bool) {
	t.Helper()
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if readOnly && info.Mode().Perm()&allWriteBits != 0 {
			t.Fatalf("expected %s to be read-only, got mode %o", p, info.Mode().Perm())
		}
		if !readOnly && info.Mode().Perm()&ownerWriteBit == 0 {
			t.Fatalf("expected %s to be writable, got mode %o", p, info.Mode().Perm())
		}
	}
}

func TestSetTreeReadOnlyAndWritable_SkipsSymlinks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	nestedDir := filepath.Join(root, "my-skill", "scripts")
	if err := os.MkdirAll(nestedDir, 0o700); err != nil {
		t.Fatalf("mkdir nestedDir: %v", err)
	}
	t.Cleanup(func() { _ = SetTreeWritable(root) })

	nestedFile := filepath.Join(nestedDir, "run.sh")
	if err := os.WriteFile(nestedFile, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatalf("write nestedFile: %v", err)
	}

	// External symlink target must NOT have its permissions modified.
	outsideTarget := filepath.Join(t.TempDir(), "external.txt")
	if err := os.WriteFile(outsideTarget, []byte("mutable\n"), 0o600); err != nil {
		t.Fatalf("write outsideTarget: %v", err)
	}
	if err := os.Symlink(outsideTarget, filepath.Join(root, "ext-link")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	if err := SetTreeReadOnly(root); err != nil {
		t.Fatalf("SetTreeReadOnly failed: %v", err)
	}
	assertTreeMode(t, []string{root, nestedDir, nestedFile}, true)
	assertTreeMode(t, []string{outsideTarget}, false)

	if err := SetTreeWritable(root); err != nil {
		t.Fatalf("SetTreeWritable failed: %v", err)
	}
	assertTreeMode(t, []string{root, nestedDir, nestedFile}, false)
}

func TestSyncRepo_InPlaceWithReadOnlySkillsDirs(t *testing.T) {
	bareDir, workDir := createBareRepoWithWorktree(t, "v1")
	for _, rel := range []string{
		filepath.Join("skills", "alpha", "SKILL.md"),
		filepath.Join("skills_proj", "icon", "beta", "SKILL.md"),
	} {
		full := filepath.Join(workDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte("v1\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	runGit(t, workDir, "add", "skills", "skills_proj")
	runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add skills")
	runGit(t, workDir, "push", "origin", "main")

	dst := filepath.Join(t.TempDir(), "agents")
	t.Cleanup(func() {
		_ = SetTreeWritable(filepath.Join(dst, "skills"))
		_ = SetTreeWritable(filepath.Join(dst, "skills_proj"))
	})

	if err := SyncRepo(bareDir, "main", dst, false); err != nil {
		t.Fatalf("initial SyncRepo failed: %v", err)
	}
	if err := SetTreeReadOnly(filepath.Join(dst, "skills")); err != nil {
		t.Fatalf("lock skills: %v", err)
	}
	if err := SetTreeReadOnly(filepath.Join(dst, "skills_proj")); err != nil {
		t.Fatalf("lock skills_proj: %v", err)
	}

	// Push an update to tracked files inside skills/ and skills_proj/.
	for _, rel := range []string{
		filepath.Join("skills", "alpha", "SKILL.md"),
		filepath.Join("skills_proj", "icon", "beta", "SKILL.md"),
	} {
		if err := os.WriteFile(filepath.Join(workDir, rel), []byte("v2\n"), 0o600); err != nil {
			t.Fatalf("update %s: %v", rel, err)
		}
	}
	runGit(t, workDir, "add", "skills", "skills_proj")
	runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "update skills")
	runGit(t, workDir, "push", "origin", "main")

	if err := SyncRepo(bareDir, "main", dst, false); err != nil {
		t.Fatalf("in-place SyncRepo on read-only skills failed: %v", err)
	}

	for _, rel := range []string{
		filepath.Join("skills", "alpha", "SKILL.md"),
		filepath.Join("skills_proj", "icon", "beta", "SKILL.md"),
	} {
		p := filepath.Join(dst, rel)
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if strings.TrimSpace(string(got)) != "v2" {
			t.Fatalf("expected v2 in %s, got %q", p, string(got))
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if info.Mode().Perm()&allWriteBits != 0 {
			t.Fatalf("expected %s to remain read-only after sync, got mode %o", p, info.Mode().Perm())
		}
	}
}

func TestSyncRepo_ForceWithReadOnlySkillsDirs(t *testing.T) {
	bareDir, workDir := createBareRepoWithWorktree(t, "v1")
	skillFile := filepath.Join(workDir, "skills", "alpha", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillFile), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", skillFile, err)
	}
	if err := os.WriteFile(skillFile, []byte("v1\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", skillFile, err)
	}
	runGit(t, workDir, "add", "skills")
	runGit(t, workDir, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add skill")
	runGit(t, workDir, "push", "origin", "main")

	dst := filepath.Join(t.TempDir(), "agents")
	t.Cleanup(func() {
		_ = SetTreeWritable(filepath.Join(dst, "skills"))
		for _, b := range utils.ListBackups(dst) {
			_ = SetTreeWritable(filepath.Join(b, "skills"))
		}
	})

	if err := SyncRepo(bareDir, "main", dst, false); err != nil {
		t.Fatalf("initial SyncRepo failed: %v", err)
	}
	if err := SetTreeReadOnly(filepath.Join(dst, "skills")); err != nil {
		t.Fatalf("lock skills: %v", err)
	}

	if err := SyncRepo(bareDir, "main", dst, true); err != nil {
		t.Fatalf("force SyncRepo on read-only skills failed: %v", err)
	}

	// Fresh clone must be re-locked read-only.
	assertTreeMode(t, []string{filepath.Join(dst, "skills"), filepath.Join(dst, "skills", "alpha", "SKILL.md")}, true)

	// Backup must exist and remain writable so PruneBackups can clean it up later.
	backups := utils.ListBackups(dst)
	if len(backups) != 1 {
		t.Fatalf("expected 1 backup, got %d (%v)", len(backups), backups)
	}
	assertTreeMode(t, []string{filepath.Join(backups[0], "skills"), filepath.Join(backups[0], "skills", "alpha", "SKILL.md")}, false)
}

func TestFetchConfigData_DoesNotSyncSubRepos(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	parentBare, parentWork := createBareRepoWithWorktree(t, "parent")
	fishBare, _ := createBareRepoWithWorktree(t, "fish-v1")
	agentsBare, _ := createBareRepoWithWorktree(t, "agents-v1")

	manifest := fmt.Sprintf(`fish:
  url: %s
  branch: main
  dest: ~/.config/fish
private_ssh:
  url: git@invalid.example.invalid:org/private.git
  branch: main
  dest: ~/private_ssh
agents:
  url: %s
  branch: main
  dest: ~/.agents
`, fishBare, agentsBare)
	if err := os.WriteFile(filepath.Join(parentWork, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	sshConfigPath := filepath.Join(parentWork, "ssh", "client", "config")
	if err := os.MkdirAll(filepath.Dir(sshConfigPath), 0o700); err != nil {
		t.Fatalf("mkdir ssh/client: %v", err)
	}
	if err := os.WriteFile(sshConfigPath, []byte("Host example\n"), 0o600); err != nil {
		t.Fatalf("write ssh config: %v", err)
	}
	runGit(t, parentWork, "add", "repos.yaml", "ssh/client/config")
	runGit(t, parentWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add repos.yaml and ssh config")
	runGit(t, parentWork, "push", "origin", "main")

	if err := fetchConfigData(defaultDataDir, false, parentBare); err != nil {
		t.Fatalf("fetchConfigData failed: %v", err)
	}

	dataDir := filepath.Join(fakeHome, ".config", "icon-data")
	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat dataDir: %v", err)
	}
	if info.Mode().Perm() != dirPerm {
		t.Fatalf("expected mode %o on icon-data, got %o", dirPerm, info.Mode().Perm())
	}
	sshInfo, err := os.Stat(filepath.Join(dataDir, "ssh", "client", "config"))
	if err != nil {
		t.Fatalf("stat ssh config: %v", err)
	}
	if sshInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600 on ssh/client/config, got %o", sshInfo.Mode().Perm())
	}

	for _, unexpected := range []string{
		filepath.Join(fakeHome, ".config", "fish"),
		filepath.Join(fakeHome, "private_ssh"),
		filepath.Join(fakeHome, ".agents"),
	} {
		if _, statErr := os.Stat(unexpected); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected %s NOT to be cloned by FetchConfigData, stat err=%v", unexpected, statErr)
		}
	}
}

func TestEnsureNamedRepo_ClonesMissingAndSkipsExisting(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	parentBare, parentWork := createBareRepoWithWorktree(t, "parent")
	fishBare, fishWork := createBareRepoWithWorktree(t, "fish-v1")
	agentsBare, _ := createBareRepoWithWorktree(t, "agents-v1")

	manifest := fmt.Sprintf(`fish:
  url: %s
  branch: main
  dest: ~/.config/fish
agents:
  url: %s
  branch: main
  dest: ~/.agents
`, fishBare, agentsBare)
	if err := os.WriteFile(filepath.Join(parentWork, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	runGit(t, parentWork, "add", "repos.yaml")
	runGit(t, parentWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add repos.yaml")
	runGit(t, parentWork, "push", "origin", "main")

	if err := fetchConfigData(defaultDataDir, false, parentBare); err != nil {
		t.Fatalf("fetchConfigData failed: %v", err)
	}

	fishPath, err := EnsureNamedRepo("fish")
	if err != nil {
		t.Fatalf("EnsureNamedRepo(fish) failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(fishPath, "content.txt"))
	if err != nil {
		t.Fatalf("read fish content.txt: %v", err)
	}
	if strings.TrimSpace(string(got)) != "fish-v1" {
		t.Fatalf("expected fish-v1, got %q", string(got))
	}
	if _, statErr := os.Stat(filepath.Join(fakeHome, ".agents")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected agents NOT to be cloned when ensuring fish, stat err=%v", statErr)
	}

	// Push an upstream update to fish; EnsureNamedRepo must be a no-op since .git already exists.
	if err = os.WriteFile(filepath.Join(fishWork, "content.txt"), []byte("fish-v2\n"), 0o600); err != nil {
		t.Fatalf("update fish content.txt: %v", err)
	}
	runGit(t, fishWork, "add", "content.txt")
	runGit(t, fishWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "fish-v2")
	runGit(t, fishWork, "push", "origin", "main")

	fishPathAgain, err := EnsureNamedRepo("fish")
	if err != nil {
		t.Fatalf("second EnsureNamedRepo(fish) failed: %v", err)
	}
	if fishPathAgain != fishPath {
		t.Fatalf("expected same path %q, got %q", fishPath, fishPathAgain)
	}
	gotAgain, err := os.ReadFile(filepath.Join(fishPathAgain, "content.txt"))
	if err != nil {
		t.Fatalf("read fish content.txt after second ensure: %v", err)
	}
	if strings.TrimSpace(string(gotAgain)) != "fish-v1" {
		t.Fatalf("expected EnsureNamedRepo to skip network sync and keep fish-v1, got %q", string(gotAgain))
	}

	// Ensure a repo with a custom dest.
	agentsPath, err := EnsureNamedRepo("agents")
	if err != nil {
		t.Fatalf("EnsureNamedRepo(agents) failed: %v", err)
	}
	gotAgents, err := os.ReadFile(filepath.Join(agentsPath, "content.txt"))
	if err != nil {
		t.Fatalf("read agents content.txt: %v", err)
	}
	if strings.TrimSpace(string(gotAgents)) != "agents-v1" {
		t.Fatalf("expected agents-v1, got %q", string(gotAgents))
	}
}

func TestEnsureNamedRepo_NotFound(t *testing.T) {
	if _, err := ensureNamedRepo(t.TempDir(), "fish"); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("expected ErrRepoNotFound when repos.yaml is missing, got: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "repos.yaml"), []byte("fish:\n  url: https://example.com/fish.git\n  dest: ~/.config/fish\n"), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	if _, err := ensureNamedRepo(dir, "unknown"); !errors.Is(err, ErrRepoNotFound) {
		t.Fatalf("expected ErrRepoNotFound for unknown repo, got: %v", err)
	}
}

func TestSyncConfigData_AllAndNamedRepos(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	parentBare, parentWork := createBareRepoWithWorktree(t, "parent")
	fishBare, _ := createBareRepoWithWorktree(t, "fish-v1")
	nvimBare, _ := createBareRepoWithWorktree(t, "nvim-v1")
	agentsBare, _ := createBareRepoWithWorktree(t, "agents-v1")

	manifest := fmt.Sprintf(`fish:
  url: %s
  branch: main
  dest: ~/.config/fish
nvim:
  url: %s
  branch: main
  dest: ~/.config/nvim
agents:
  url: %s
  branch: main
  dest: ~/.agents
`, fishBare, nvimBare, agentsBare)
	if err := os.WriteFile(filepath.Join(parentWork, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	runGit(t, parentWork, "add", "repos.yaml")
	runGit(t, parentWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add repos.yaml")
	runGit(t, parentWork, "push", "origin", "main")

	dataDir := filepath.Join(fakeHome, ".config", "icon-data")

	// Simulate `icon data fish`: only fish should be synced.
	if err := syncConfigData(dataDir, parentBare, false, false, []string{"fish"}); err != nil {
		t.Fatalf("syncConfigData(fish) failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fakeHome, ".config", "fish", "content.txt")); err != nil {
		t.Fatalf("expected fish to be synced: %v", err)
	}
	for _, unexpected := range []string{
		filepath.Join(fakeHome, ".config", "nvim"),
		filepath.Join(fakeHome, ".agents"),
	} {
		if _, err := os.Stat(unexpected); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s NOT to be synced when requesting only fish, stat err=%v", unexpected, err)
		}
	}

	// Simulate `icon data` (no args): all repos should be synced.
	if err := syncConfigData(dataDir, parentBare, false, false, nil); err != nil {
		t.Fatalf("syncConfigData(all) failed: %v", err)
	}
	for _, expected := range []string{
		filepath.Join(fakeHome, ".config", "fish", "content.txt"),
		filepath.Join(fakeHome, ".config", "nvim", "content.txt"),
		filepath.Join(fakeHome, ".agents", "content.txt"),
	} {
		if _, err := os.Stat(expected); err != nil {
			t.Fatalf("expected %s to be synced by `icon data` (no args): %v", expected, err)
		}
	}
}

func TestSyncSubRepos_ContinuesOnErrorAndReportsAll(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	fishBare, _ := createBareRepoWithWorktree(t, "fish-v1")
	nvimBare, _ := createBareRepoWithWorktree(t, "nvim-v1")
	missingA := filepath.Join(t.TempDir(), "missing-agents")
	missingM := filepath.Join(t.TempDir(), "missing-middle")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`agents:
  url: %s
  branch: main
  dest: ~/.agents
fish:
  url: %s
  branch: main
  dest: ~/.config/fish
middle_fail:
  url: %s
  branch: main
  dest: ~/middle_fail
nvim:
  url: %s
  branch: main
  dest: ~/.config/nvim
`, missingA, fishBare, missingM, nvimBare)
	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	_, err := syncSubRepos(baseDir, false, nil)
	if err == nil {
		t.Fatalf("expected error when some sub-repos fail to sync")
	}
	for _, failedName := range []string{"agents", "middle_fail"} {
		if !strings.Contains(err.Error(), failedName) {
			t.Fatalf("expected error to mention %q, got: %v", failedName, err)
		}
	}

	for _, expected := range []string{
		filepath.Join(fakeHome, ".config", "fish", "content.txt"),
		filepath.Join(fakeHome, ".config", "nvim", "content.txt"),
	} {
		if _, statErr := os.Stat(expected); statErr != nil {
			t.Fatalf("expected %s to be synced despite earlier failure: %v", expected, statErr)
		}
	}
}

func TestSyncConfigData_ForceContinuesAfterSubRepoFailure(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)

	parentBare, parentWork := createBareRepoWithWorktree(t, "parent")
	fishBare, _ := createBareRepoWithWorktree(t, "fish-v1")
	nvimBare, _ := createBareRepoWithWorktree(t, "nvim-v1")
	missingAgents := filepath.Join(t.TempDir(), "missing-agents")

	manifest := fmt.Sprintf(`agents:
  url: %s
  branch: main
  dest: ~/.agents
fish:
  url: %s
  branch: main
  dest: ~/.config/fish
nvim:
  url: %s
  branch: main
  dest: ~/.config/nvim
`, missingAgents, fishBare, nvimBare)
	if err := os.WriteFile(filepath.Join(parentWork, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}
	runGit(t, parentWork, "add", "repos.yaml")
	runGit(t, parentWork, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-m", "add repos.yaml")
	runGit(t, parentWork, "push", "origin", "main")

	dataDir := filepath.Join(fakeHome, ".config", "icon-data")
	err := syncConfigData(dataDir, parentBare, true, true, nil)
	if err == nil {
		t.Fatalf("expected error when agents sub-repo fails")
	}
	if !strings.Contains(err.Error(), "agents") {
		t.Fatalf("expected error to mention agents, got: %v", err)
	}
	for _, expected := range []string{
		filepath.Join(fakeHome, ".config", "fish", "content.txt"),
		filepath.Join(fakeHome, ".config", "nvim", "content.txt"),
	} {
		if _, statErr := os.Stat(expected); statErr != nil {
			t.Fatalf("expected %s to be synced after --force despite agents failure: %v", expected, statErr)
		}
	}
}
