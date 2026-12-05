package ai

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
	"gopkg.in/yaml.v3"
	"legendu.net/icon/cmd/icon"
	"legendu.net/icon/utils"
)

const (
	defaultAgentsURL    = "git@github.com:legendu-net/agents.git"
	defaultAgentsBranch = "main"
	defaultAgentsDir    = "~/.agents"
	defaultReposDir     = "~/repos"
	agentsConfigFile    = "agents.yaml"
)

type externalSkill struct {
	Name   string `yaml:"name"`
	Source string `yaml:"source"`
}

type agentsConfig struct {
	ReposDirs      []string        `yaml:"repos_dirs"`
	ExternalSkills []externalSkill `yaml:"external_skills"`
}

func loadAgentsConfig(agentsDir string) (agentsConfig, error) {
	manifestPath := filepath.Join(utils.NormalizePath(agentsDir), agentsConfigFile)
	content, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return agentsConfig{ReposDirs: []string{defaultReposDir}}, nil
		}
		return agentsConfig{}, fmt.Errorf("reading %s: %w", manifestPath, err)
	}

	var raw agentsConfig
	if err = yaml.Unmarshal(content, &raw); err != nil {
		return agentsConfig{}, fmt.Errorf("parsing %s: %w", manifestPath, err)
	}

	reposDirs := make([]string, 0, len(raw.ReposDirs))
	for i, dir := range raw.ReposDirs {
		trimmed := strings.TrimSpace(dir)
		if trimmed == "" {
			return agentsConfig{}, fmt.Errorf("empty repos_dirs entry at index %d in %s", i, manifestPath)
		}
		reposDirs = append(reposDirs, trimmed)
	}
	if len(reposDirs) == 0 {
		reposDirs = []string{defaultReposDir}
	}

	skills := make([]externalSkill, 0, len(raw.ExternalSkills))
	for i, skill := range raw.ExternalSkills {
		name := strings.TrimSpace(skill.Name)
		source := strings.TrimSpace(skill.Source)
		if name == "" || name == "." || name == parentDirRef || strings.ContainsAny(name, `/\`) {
			return agentsConfig{}, fmt.Errorf("invalid external skill name %q at index %d in %s", skill.Name, i, manifestPath)
		}
		if source == "" || strings.HasPrefix(source, "-") {
			return agentsConfig{}, fmt.Errorf("invalid external skill source %q for %q in %s", skill.Source, name, manifestPath)
		}
		skills = append(skills, externalSkill{
			Name:   name,
			Source: source,
		})
	}

	return agentsConfig{
		ReposDirs:      reposDirs,
		ExternalSkills: skills,
	}, nil
}

func runNpxSkillsAdd(source string) error {
	if _, err := exec.LookPath("npx"); err != nil {
		return fmt.Errorf("npx is required to install external skill %q but was not found in PATH: %w", source, err)
	}
	cmd := exec.CommandContext(context.Background(), "npx", "skills", "add", source, "-g", "-y")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installing external skill %q: %w", source, err)
	}
	return nil
}

func installExternalSkills(agentsDir string, skills []externalSkill, force bool, runAdd func(source string) error) error {
	if len(skills) == 0 {
		return nil
	}
	if runAdd == nil {
		runAdd = runNpxSkillsAdd
	}

	skillsDir := filepath.Join(utils.NormalizePath(agentsDir), "skills")
	for _, skill := range skills {
		skillPath := filepath.Join(skillsDir, skill.Name)
		_, statErr := os.Lstat(skillPath)
		if statErr == nil && !force {
			log.Printf("Skipping external skill %s: %s already exists.\n", skill.Name, skillPath)
			continue
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("checking external skill %s: %w", skill.Name, statErr)
		}
		if runErr := runAdd(skill.Source); runErr != nil {
			return runErr
		}
	}
	return nil
}

func findAgentsifyRepos(reposDirs []string) ([]string, error) {
	var repos []string
	seen := make(map[string]struct{})
	for _, reposDir := range reposDirs {
		dir := utils.NormalizePath(reposDir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				log.Printf("Skipping project-level skills update: %s does not exist.\n", dir)
				continue
			}
			return nil, fmt.Errorf("reading %s: %w", dir, err)
		}

		for _, entry := range entries {
			repoDir := filepath.Join(dir, entry.Name())
			info, statErr := os.Stat(repoDir)
			if statErr != nil || !info.IsDir() {
				continue
			}
			linksInfo, linksErr := os.Stat(filepath.Join(repoDir, ".agents", "links.txt"))
			if linksErr != nil || linksInfo.IsDir() {
				continue
			}
			resolved, evalErr := filepath.EvalSymlinks(repoDir)
			if evalErr != nil {
				resolved = repoDir
			}
			if _, dup := seen[resolved]; dup {
				continue
			}
			seen[resolved] = struct{}{}
			repos = append(repos, repoDir)
		}
	}
	return repos, nil
}

func updateProjectSkills(reposDirs []string) error {
	repos, err := findAgentsifyRepos(reposDirs)
	if err != nil || len(repos) == 0 {
		return err
	}
	if _, err = exec.LookPath("agentsify"); err != nil {
		return fmt.Errorf("agentsify is required to update project-level skills but was not found in PATH: %w", err)
	}
	for _, repoDir := range repos {
		log.Printf("Updating project-level skills in %s...\n", repoDir)
		cmd := exec.CommandContext(context.Background(), "agentsify")
		cmd.Dir = repoDir
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if runErr := cmd.Run(); runErr != nil {
			return fmt.Errorf("running agentsify in %s: %w", repoDir, runErr)
		}
	}
	return nil
}

func setAgentSkillsReadOnly(agentsDir string, readOnly bool) error {
	base := utils.NormalizePath(agentsDir)
	for _, sub := range icon.ReadOnlySkillSubdirs() {
		dir := filepath.Join(base, sub)
		var err error
		if readOnly {
			err = icon.SetTreeReadOnly(dir)
		} else {
			err = icon.SetTreeWritable(dir)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func syncExternalSkillsWithLock(agentsDir string, skills []externalSkill, force bool, runAdd func(source string) error) (retErr error) {
	if err := setAgentSkillsReadOnly(agentsDir, false); err != nil {
		return err
	}
	defer func() {
		if lockErr := setAgentSkillsReadOnly(agentsDir, true); lockErr != nil && retErr == nil {
			retErr = lockErr
		}
	}()
	return installExternalSkills(agentsDir, skills, force, runAdd)
}

func configAgents(force bool) error {
	icon.FetchConfigData(false, "")
	agentsDir, err := icon.SyncNamedRepo("agents", force)
	if errors.Is(err, icon.ErrRepoNotFound) {
		agentsDir = defaultAgentsDir
		err = icon.SyncRepo(defaultAgentsURL, defaultAgentsBranch, agentsDir, force)
	}
	if err != nil {
		return fmt.Errorf("syncing agents repo: %w", err)
	}
	cfg, err := loadAgentsConfig(agentsDir)
	if err != nil {
		return err
	}
	if installErr := syncExternalSkillsWithLock(agentsDir, cfg.ExternalSkills, force, nil); installErr != nil {
		return installErr
	}
	return updateProjectSkills(cfg.ReposDirs)
}

// Configure AI agents and external skills.
func agents(cmd *cobra.Command, _ []string) {
	if utils.GetBoolFlag(cmd, "config") {
		if err := configAgents(utils.GetBoolFlag(cmd, "force")); err != nil {
			log.Fatalf("Failed to configure agents: %v", err)
		}
	}
}

var agentsCmd = &cobra.Command{
	Use:   "agents",
	Short: "Configure AI agents and external skills.",
	Run:   agents,
}

func ConfigAgentsCmd(rootCmd *cobra.Command) {
	agentsCmd.Flags().BoolP("config", "c", false, "Configure AI agents (~/.agents and external skills).")
	agentsCmd.Flags().Bool("force", false, "Force re-cloning ~/.agents and reinstalling external skills.")
	rootCmd.AddCommand(agentsCmd)
}
