package ai

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"legendu.net/icon/cmd/icon"
)

func TestLoadAgentsConfig_MissingFile(t *testing.T) {
	cfg, err := loadAgentsConfig(t.TempDir())
	if err != nil {
		t.Fatalf("expected nil error when agents.yaml is missing, got: %v", err)
	}
	if len(cfg.ExternalSkills) != 0 {
		t.Fatalf("expected 0 external skills, got %d", len(cfg.ExternalSkills))
	}
	wantReposDirs := []string{defaultReposDir}
	if !slices.Equal(cfg.ReposDirs, wantReposDirs) {
		t.Fatalf("expected default repos_dirs %v, got %v", wantReposDirs, cfg.ReposDirs)
	}
}

func TestLoadAgentsConfig_Valid(t *testing.T) {
	dir := t.TempDir()
	manifest := `repos_dirs:
  - ~/repos
  - ~/work/repos
external_skills:
  - name: find-skills
    source: vercel-labs/skills@find-skills
  - name: other-skill
    source: example/repo@other-skill
`
	if err := os.WriteFile(filepath.Join(dir, agentsConfigFile), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	cfg, err := loadAgentsConfig(dir)
	if err != nil {
		t.Fatalf("loadAgentsConfig failed: %v", err)
	}
	wantReposDirs := []string{"~/repos", "~/work/repos"}
	if !slices.Equal(cfg.ReposDirs, wantReposDirs) {
		t.Fatalf("expected repos_dirs %v, got %v", wantReposDirs, cfg.ReposDirs)
	}
	if len(cfg.ExternalSkills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(cfg.ExternalSkills))
	}
	if cfg.ExternalSkills[0].Name != "find-skills" || cfg.ExternalSkills[0].Source != "vercel-labs/skills@find-skills" {
		t.Fatalf("unexpected first skill: %+v", cfg.ExternalSkills[0])
	}
	if cfg.ExternalSkills[1].Name != "other-skill" || cfg.ExternalSkills[1].Source != "example/repo@other-skill" {
		t.Fatalf("unexpected second skill: %+v", cfg.ExternalSkills[1])
	}
}

func TestLoadAgentsConfig_OmittedReposDirsDefaultsToDefault(t *testing.T) {
	dir := t.TempDir()
	manifest := `external_skills:
  - name: find-skills
    source: vercel-labs/skills@find-skills
`
	if err := os.WriteFile(filepath.Join(dir, agentsConfigFile), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	cfg, err := loadAgentsConfig(dir)
	if err != nil {
		t.Fatalf("loadAgentsConfig failed: %v", err)
	}
	wantReposDirs := []string{defaultReposDir}
	if !slices.Equal(cfg.ReposDirs, wantReposDirs) {
		t.Fatalf("expected default repos_dirs %v when omitted, got %v", wantReposDirs, cfg.ReposDirs)
	}
}

func TestLoadAgentsConfig_ValidationErrors(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
	}{
		{
			name:     "malformed yaml",
			manifest: "external_skills:\n  - name: [broken\n",
		},
		{
			name: "empty repos_dirs entry",
			manifest: `repos_dirs:
  - ""
`,
		},
		{
			name: "empty name",
			manifest: `external_skills:
  - name: ""
    source: vercel-labs/skills@find-skills
`,
		},
		{
			name: "path traversal name",
			manifest: `external_skills:
  - name: "../escape"
    source: vercel-labs/skills@find-skills
`,
		},
		{
			name: "nested slash name",
			manifest: `external_skills:
  - name: "foo/bar"
    source: vercel-labs/skills@find-skills
`,
		},
		{
			name: "empty source",
			manifest: `external_skills:
  - name: find-skills
    source: ""
`,
		},
		{
			name: "source starting with dash",
			manifest: `external_skills:
  - name: find-skills
    source: --evil
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, agentsConfigFile), []byte(tc.manifest), 0o600); err != nil {
				t.Fatalf("write manifest: %v", err)
			}
			if _, err := loadAgentsConfig(dir); err == nil {
				t.Fatalf("expected error for case %q, got nil", tc.name)
			}
		})
	}
}

func TestInstallExternalSkills_SkipAndForce(t *testing.T) {
	dir := t.TempDir()
	skills := []externalSkill{
		{Name: "existing-skill", Source: "org/repo@existing-skill"},
		{Name: "missing-skill", Source: "org/repo@missing-skill"},
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills", "existing-skill"), 0o700); err != nil {
		t.Fatalf("mkdir existing-skill: %v", err)
	}

	var installed []string
	fakeAdd := func(source string) error {
		installed = append(installed, source)
		return nil
	}

	if err := installExternalSkills(dir, skills, false, fakeAdd); err != nil {
		t.Fatalf("installExternalSkills(force=false) failed: %v", err)
	}
	wantNonForce := []string{"org/repo@missing-skill"}
	if !slices.Equal(installed, wantNonForce) {
		t.Fatalf("expected %v, got %v", wantNonForce, installed)
	}

	installed = nil
	if err := installExternalSkills(dir, skills, true, fakeAdd); err != nil {
		t.Fatalf("installExternalSkills(force=true) failed: %v", err)
	}
	wantForce := []string{"org/repo@existing-skill", "org/repo@missing-skill"}
	if !slices.Equal(installed, wantForce) {
		t.Fatalf("expected %v, got %v", wantForce, installed)
	}
}

func TestRunNpxSkillsAdd_MissingNpx(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := runNpxSkillsAdd("vercel-labs/skills@find-skills")
	if err == nil {
		t.Fatalf("expected error when npx is not in PATH")
	}
	if !strings.Contains(err.Error(), "npx") {
		t.Fatalf("expected error mentioning npx, got: %v", err)
	}
}

func makeRepoWithLinks(t *testing.T, dir string) {
	t.Helper()
	agentsDir := filepath.Join(dir, ".agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", agentsDir, err)
	}
	if err := os.WriteFile(filepath.Join(agentsDir, "links.txt"), []byte("skills\n"), 0o600); err != nil {
		t.Fatalf("write links.txt in %s: %v", agentsDir, err)
	}
}

func TestUpdateProjectSkills_MissingReposDir(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if err := updateProjectSkills([]string{missing}); err != nil {
		t.Fatalf("expected nil error when repos dir is missing, got: %v", err)
	}
}

func TestFindAgentsifyRepos_FiltersAndFollowsSymlinks(t *testing.T) {
	reposDir := t.TempDir()
	externalTarget := filepath.Join(t.TempDir(), "linked-repo")
	makeRepoWithLinks(t, externalTarget)

	// Matching regular repo
	alpha := filepath.Join(reposDir, "alpha")
	makeRepoWithLinks(t, alpha)

	// Matching symlinked repo
	betaLink := filepath.Join(reposDir, "beta-link")
	if err := os.Symlink(externalTarget, betaLink); err != nil {
		t.Fatalf("symlink beta-link: %v", err)
	}

	// Non-matching: plain file
	if err := os.WriteFile(filepath.Join(reposDir, "README.md"), []byte("hi\n"), 0o600); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	// Non-matching: dir without .agents/links.txt
	if err := os.MkdirAll(filepath.Join(reposDir, "node_modules"), 0o700); err != nil {
		t.Fatalf("mkdir node_modules: %v", err)
	}
	// Non-matching: broken symlink
	if err := os.Symlink(filepath.Join(t.TempDir(), "nonexistent"), filepath.Join(reposDir, "broken-link")); err != nil {
		t.Fatalf("symlink broken-link: %v", err)
	}
	// Non-matching: .agents/links.txt is a directory instead of a file
	if err := os.MkdirAll(filepath.Join(reposDir, "weird", ".agents", "links.txt"), 0o700); err != nil {
		t.Fatalf("mkdir weird links.txt dir: %v", err)
	}

	got, err := findAgentsifyRepos([]string{reposDir})
	if err != nil {
		t.Fatalf("findAgentsifyRepos failed: %v", err)
	}
	want := []string{alpha, betaLink}
	if !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestFindAgentsifyRepos_MultipleDirsAndCrossDirDedup(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	missingDir := filepath.Join(t.TempDir(), "missing")

	repoA := filepath.Join(dir1, "alpha")
	makeRepoWithLinks(t, repoA)

	repoB := filepath.Join(dir2, "beta")
	makeRepoWithLinks(t, repoB)

	// Symlink in dir2 pointing to repoA in dir1 — should be deduplicated across dirs.
	dupLink := filepath.Join(dir2, "alpha-dup")
	if err := os.Symlink(repoA, dupLink); err != nil {
		t.Fatalf("symlink alpha-dup: %v", err)
	}

	got, err := findAgentsifyRepos([]string{dir1, missingDir, dir2})
	if err != nil {
		t.Fatalf("findAgentsifyRepos failed: %v", err)
	}
	want := []string{repoA, repoB}
	if !slices.Equal(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
}

func TestUpdateProjectSkills_RunsStubInEachMatchingDir(t *testing.T) {
	reposDir := t.TempDir()
	externalTarget := filepath.Join(t.TempDir(), "external-proj")
	makeRepoWithLinks(t, externalTarget)

	repoA := filepath.Join(reposDir, "a-repo")
	makeRepoWithLinks(t, repoA)

	repoBLink := filepath.Join(reposDir, "b-link")
	if err := os.Symlink(externalTarget, repoBLink); err != nil {
		t.Fatalf("symlink b-link: %v", err)
	}

	// Unrelated dir without .agents/links.txt should not be invoked.
	if err := os.MkdirAll(filepath.Join(reposDir, "c-plain"), 0o700); err != nil {
		t.Fatalf("mkdir c-plain: %v", err)
	}

	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "invocations.log")
	stubPath := filepath.Join(binDir, "agentsify")
	stubScript := "#!/bin/sh\npwd -P >> \"$AGENTSIFY_LOG\"\n"
	if err := os.WriteFile(stubPath, []byte(stubScript), 0o600); err != nil {
		t.Fatalf("write stub agentsify: %v", err)
	}
	if err := os.Chmod(stubPath, 0o700); err != nil {
		t.Fatalf("chmod stub agentsify: %v", err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGENTSIFY_LOG", logFile)

	if err := updateProjectSkills([]string{reposDir}); err != nil {
		t.Fatalf("updateProjectSkills failed: %v", err)
	}

	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read invocations log: %v", err)
	}
	gotLines := strings.Split(strings.TrimSpace(string(raw)), "\n")

	resolvedA, err := filepath.EvalSymlinks(repoA)
	if err != nil {
		t.Fatalf("eval repoA: %v", err)
	}
	resolvedB, err := filepath.EvalSymlinks(repoBLink)
	if err != nil {
		t.Fatalf("eval repoBLink: %v", err)
	}
	wantLines := []string{resolvedA, resolvedB}
	if !slices.Equal(gotLines, wantLines) {
		t.Fatalf("expected agentsify runs in %v, got %v", wantLines, gotLines)
	}
}

func TestUpdateProjectSkills_MissingAgentsifyBinary(t *testing.T) {
	reposDir := t.TempDir()
	makeRepoWithLinks(t, filepath.Join(reposDir, "proj"))

	t.Setenv("PATH", t.TempDir())
	err := updateProjectSkills([]string{reposDir})
	if err == nil {
		t.Fatalf("expected error when agentsify is not in PATH")
	}
	if !strings.Contains(err.Error(), "agentsify") {
		t.Fatalf("expected error mentioning agentsify, got: %v", err)
	}
}

func TestSyncExternalSkillsWithLock_UnlocksDuringInstallAndRelocksAfter(t *testing.T) {
	agentsDir := t.TempDir()
	skillsDir := filepath.Join(agentsDir, "skills")
	skillsProjDir := filepath.Join(agentsDir, "skills_proj")
	t.Cleanup(func() {
		_ = icon.SetTreeWritable(skillsDir)
		_ = icon.SetTreeWritable(skillsProjDir)
	})

	existingFile := filepath.Join(skillsDir, "builtin", "SKILL.md")
	projFile := filepath.Join(skillsProjDir, "icon", "demo", "SKILL.md")
	for _, f := range []string{existingFile, projFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", f, err)
		}
		if err := os.WriteFile(f, []byte("content\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", f, err)
		}
	}

	// Start with read-only skills and skills_proj.
	if err := icon.SetTreeReadOnly(skillsDir); err != nil {
		t.Fatalf("lock skillsDir: %v", err)
	}
	if err := icon.SetTreeReadOnly(skillsProjDir); err != nil {
		t.Fatalf("lock skillsProjDir: %v", err)
	}

	skills := []externalSkill{
		{Name: "new-skill", Source: "org/repo@new-skill"},
	}

	installedPath := filepath.Join(skillsDir, "new-skill", "SKILL.md")
	fakeAdd := func(_ string) error {
		// Verify skillsDir is writable while installing external skills.
		if err := os.MkdirAll(filepath.Dir(installedPath), 0o700); err != nil {
			return err
		}
		return os.WriteFile(installedPath, []byte("installed\n"), 0o600)
	}

	if err := syncExternalSkillsWithLock(agentsDir, skills, false, fakeAdd); err != nil {
		t.Fatalf("syncExternalSkillsWithLock failed: %v", err)
	}

	// Both skills/ (including newly installed skill) and skills_proj/ must be read-only afterward.
	for _, p := range []string{skillsDir, existingFile, installedPath, skillsProjDir, projFile} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if info.Mode().Perm()&0o222 != 0 {
			t.Fatalf("expected %s to be read-only after install, got mode %o", p, info.Mode().Perm())
		}
	}

	// Also verify re-lock happens on error paths via defer.
	failErr := errors.New("boom")
	err := syncExternalSkillsWithLock(agentsDir, skills, true, func(_ string) error {
		return failErr
	})
	if !errors.Is(err, failErr) {
		t.Fatalf("expected %v, got %v", failErr, err)
	}
	for _, p := range []string{skillsDir, skillsProjDir} {
		info, statErr := os.Stat(p)
		if statErr != nil {
			t.Fatalf("stat %s after error: %v", p, statErr)
		}
		if info.Mode().Perm()&0o222 != 0 {
			t.Fatalf("expected %s to be re-locked after error, got mode %o", p, info.Mode().Perm())
		}
	}
}
