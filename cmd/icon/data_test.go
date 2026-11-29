package icon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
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

func TestCloneSubRepos_MissingManifest(t *testing.T) {
	dir := t.TempDir()
	if err := cloneSubRepos(dir); err != nil {
		t.Fatalf("expected nil error when repos.yaml is missing, got: %v", err)
	}
}

func TestCloneSubRepos_WithAndWithoutBranch(t *testing.T) {
	srcRepo := createTempGitRepo(t, "main", "feature")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`with_branch:
  url: %s
  branch: feature
default_branch:
  url: %s
`, srcRepo, srcRepo)

	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if err := cloneSubRepos(baseDir); err != nil {
		t.Fatalf("cloneSubRepos failed: %v", err)
	}

	gotFeature, err := os.ReadFile(filepath.Join(baseDir, "with_branch", "branch.txt"))
	if err != nil {
		t.Fatalf("read with_branch/branch.txt: %v", err)
	}
	if strings.TrimSpace(string(gotFeature)) != "feature" {
		t.Fatalf("expected feature branch content, got %q", string(gotFeature))
	}

	gotDefault, err := os.ReadFile(filepath.Join(baseDir, "default_branch", "branch.txt"))
	if err != nil {
		t.Fatalf("read default_branch/branch.txt: %v", err)
	}
	if strings.TrimSpace(string(gotDefault)) != "main" {
		t.Fatalf("expected main branch content, got %q", string(gotDefault))
	}
}

func TestCloneSubRepos_ValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
	}{
		{
			name: "empty URL",
			manifest: `fish:
  url: ""
`,
		},
		{
			name: "URL starting with dash",
			manifest: `fish:
  url: --upload-pack=evil
`,
		},
		{
			name: "branch starting with dash",
			manifest: `fish:
  url: https://example.com/repo.git
  branch: --evil
`,
		},
		{
			name: "absolute path key",
			manifest: `/tmp/escape:
  url: https://example.com/repo.git
`,
		},
		{
			name: "dot key",
			manifest: `".":
  url: https://example.com/repo.git
`,
		},
		{
			name: "parent traversal key",
			manifest: `"../escape":
  url: https://example.com/repo.git
`,
		},
		{
			name: "nested parent traversal key",
			manifest: `"a/../../escape":
  url: https://example.com/repo.git
`,
		},
		{
			name: "empty key",
			manifest: `"":
  url: https://example.com/repo.git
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
"./fish":
  url: https://example.com/repo2.git
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "repos.yaml"), []byte(tc.manifest), 0o600); err != nil {
				t.Fatalf("write repos.yaml: %v", err)
			}
			if err := cloneSubRepos(dir); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestCloneSubRepos_SymlinkEscape(t *testing.T) {
	outsideDir := t.TempDir()
	baseDir := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(baseDir, "link")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}

	manifest := `link/subrepo:
  url: https://example.com/repo.git
`
	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if err := cloneSubRepos(baseDir); err == nil {
		t.Fatalf("expected error for symlink escape, got nil")
	}
}

func TestCloneSubRepos_NonExistentBranch(t *testing.T) {
	srcRepo := createTempGitRepo(t, "main", "")
	baseDir := t.TempDir()

	manifest := fmt.Sprintf(`broken:
  url: %s
  branch: does-not-exist
`, srcRepo)
	if err := os.WriteFile(filepath.Join(baseDir, "repos.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write repos.yaml: %v", err)
	}

	if err := cloneSubRepos(baseDir); err == nil {
		t.Fatalf("expected error when cloning non-existent branch, got nil")
	}
}
