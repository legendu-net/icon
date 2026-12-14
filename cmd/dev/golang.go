package dev

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"legendu.net/icon/utils"
)

const (
	goBinDir        = "/usr/local/go/bin"
	golangCiLintBin = "golangci-lint"
)

var (
	goBuildVersionRe = regexp.MustCompile(`^\d+\.\d+(?:\.\d+)?(?:(?:rc|beta)\d+)?$`)

	// Package-level seams for unit tests.
	golangInstallGo          = installGoLang
	golangInstallLinterToDir = installGoLangCiLintToDir
	golangReadBuildVersion   = readGoVersionFromBinary
	golangInstallBin         = installBinaryFile
)

func parseGoBuildVersion(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty Go version in build info")
	}
	ver, ok := strings.CutPrefix(trimmed, "go")
	if !ok || !goBuildVersionRe.MatchString(ver) {
		return "", fmt.Errorf("unparseable Go version %q in build info", raw)
	}
	return ver, nil
}

func readGoVersionFromBinary(binPath string) (string, error) {
	info, err := buildinfo.ReadFile(binPath)
	if err != nil {
		return "", fmt.Errorf("failed to read Go build info from %q: %w", binPath, err)
	}
	return parseGoBuildVersion(info.GoVersion)
}

func getGolangVersion() (string, error) {
	url := "https://github.com/golang/go/tags"
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	if err != nil {
		return "", fmt.Errorf("failed to create a HTTP GET request to the URL '%s' with context: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("the HTTP GET request to the URL '%s' failed: %w", url, err)
	}
	defer resp.Body.Close()
	html := utils.ReadAllAsText(resp.Body)
	if utils.IsErrorHTTPResponse(resp) {
		return "", fmt.Errorf("failed to read the body of the response of the HTTP GET request: %w", err)
	}
	re := regexp.MustCompile(`tag/go(\d+\.\d+\.\d+)`)
	return re.FindStringSubmatch(html)[1], nil
}

func installGoLang(prefix, ver string) {
	if ver == "" {
		var err error
		ver, err = getGolangVersion()
		if err != nil {
			log.Fatal(err)
		}
	}
	ver = strings.TrimPrefix(strings.TrimPrefix(ver, "go"), "v")
	url := utils.Format("https://go.dev/dl/go{ver}.{os}-{arch}.tar.gz", map[string]string{
		"ver":  ver,
		"os":   runtime.GOOS,
		"arch": utils.HostKernelArch(),
	})
	goTgz, err := utils.DownloadFile(url, "go_*.tar.gz", true)
	if err != nil {
		log.Fatal(err)
	}
	cmd := utils.Format(`{prefix} rm -rf /usr/local/go \
				&& {prefix} tar -C /usr/local/ -xzf {goTgz}`,
		map[string]string{
			"prefix": prefix,
			"goTgz":  goTgz,
		},
	)
	utils.RunCmd(cmd)
}

func installGoLangCiLintToDir(prefix, binDir, ver string) {
	if ver != "" && !strings.HasPrefix(ver, "v") {
		ver = "v" + ver
	}
	script := "https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh"
	cmd := utils.Format(`set -o pipefail; curl -sSfL {script} | {prefix} sh -s -- -b '{binDir}' {ver}`, map[string]string{
		"script": script,
		"prefix": prefix,
		"binDir": binDir,
		"ver":    ver,
	})
	utils.RunCmd(cmd)
}

func installBinaryFile(prefix, srcBin, dstBin string) {
	cmd := utils.Format(`{prefix} install -m 0755 '{src}' '{dst}'`, map[string]string{
		"prefix": prefix,
		"src":    srcBin,
		"dst":    dstBin,
	})
	utils.RunCmd(cmd)
}

func installGoAndLinter(prefix, goVer, lintVer string) error {
	goVer = strings.TrimSpace(goVer)
	lintVer = strings.TrimSpace(lintVer)
	if goVer != "" {
		golangInstallGo(prefix, goVer)
		golangInstallLinterToDir(prefix, goBinDir, lintVer)
		return nil
	}

	tmpDir, err := os.MkdirTemp("", "icon-golangci-lint-*")
	if err != nil {
		return fmt.Errorf("creating temporary directory for %s: %w", golangCiLintBin, err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	golangInstallLinterToDir("", tmpDir, lintVer)

	tmpBin := filepath.Join(tmpDir, golangCiLintBin)
	detectedGoVer, err := golangReadBuildVersion(tmpBin)
	if err != nil {
		return fmt.Errorf("detecting Go version from %s binary: %w", golangCiLintBin, err)
	}
	log.Printf("Installing Go %s to match %s build version.", detectedGoVer, golangCiLintBin)

	golangInstallGo(prefix, detectedGoVer)
	golangInstallBin(prefix, tmpBin, filepath.Join(goBinDir, golangCiLintBin))
	return nil
}

func installGoPls(prefix string) {
	cmd := utils.Format("{prefix} env GOBIN=/usr/local/go/bin /usr/local/go/bin/go install golang.org/x/tools/gopls@latest", map[string]string{
		"prefix": prefix,
	})
	utils.RunCmd(cmd)
}

// Install and configure Golang.
func golang(cmd *cobra.Command, _ []string) {
	prefix := utils.GetCommandPrefix(false, map[string]uint32{
		"/usr/local/go":  unix.W_OK | unix.R_OK,
		"/usr/local":     unix.W_OK | unix.R_OK,
		"/usr/local/bin": unix.W_OK | unix.R_OK,
	})
	if utils.GetBoolFlag(cmd, "install") {
		if err := installGoAndLinter(
			prefix,
			utils.GetStringFlag(cmd, "go-version"),
			utils.GetStringFlag(cmd, "golangci-lint-version"),
		); err != nil {
			log.Fatal(err)
		}
		if utils.GetBoolFlag(cmd, "gopls") {
			installGoPls(prefix)
		}
	}
	if utils.GetBoolFlag(cmd, "config") {
		if utils.IsLinux() {
			usrLocalBin := "/usr/local/bin"
			entries := utils.ReadDir(goBinDir)
			for _, entry := range entries {
				file := filepath.Join(goBinDir, entry.Name())
				utils.RemoveAll(filepath.Join(usrLocalBin, filepath.Base(file)))
				utils.SymlinkIntoDir(file, usrLocalBin)
			}
		} else {
		}
	}
	if utils.GetBoolFlag(cmd, "uninstall") {
	}
}

var golangCmd = &cobra.Command{
	Use:     "golang",
	Aliases: []string{"go"},
	Short:   "Install and configure Golang.",
	//Args:  cobra.ExactArgs(1),
	Run: golang,
}

func ConfigGolangCmd(rootCmd *cobra.Command) {
	golangCmd.Flags().BoolP("install", "i", false, "Install Golang.")
	golangCmd.Flags().BoolP("uninstall", "u", false, "Uninstall Golang.")
	golangCmd.Flags().BoolP("config", "c", false, "Configure Golang.")
	golangCmd.Flags().String(
		"go-version",
		"",
		"The version (e.g., 1.25.1) of Golang to install (default: match the Go version golangci-lint was built with).",
	)
	golangCmd.Flags().String("golangci-lint-version", "", "The version (e.g., v2.5.0) of golangci-lint to install (default: the latest).")
	golangCmd.Flags().Bool("gopls", false, "Install gopls (the Go language server) too.")
	golangCmd.Flags().Bool("no-backup", false, "Do not backup existing configuration files.")
	golangCmd.Flags().Bool("copy", false, "Make copies (instead of symbolic links) of configuration files.")
	rootCmd.AddCommand(golangCmd)
}
