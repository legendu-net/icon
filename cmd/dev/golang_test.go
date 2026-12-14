package dev

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testSudoPrefix = "sudo"

func stubGolangEnv(t *testing.T) {
	t.Helper()
	origInstallGo := golangInstallGo
	origInstallLinter := golangInstallLinterToDir
	origReadBuildVer := golangReadBuildVersion
	origInstallBin := golangInstallBin
	t.Cleanup(func() {
		golangInstallGo = origInstallGo
		golangInstallLinterToDir = origInstallLinter
		golangReadBuildVersion = origReadBuildVer
		golangInstallBin = origInstallBin
	})
}

func TestParseGoBuildVersion(t *testing.T) {
	validCases := []struct {
		raw  string
		want string
	}{
		{raw: "go1.24.2", want: "1.24.2"},
		{raw: "go1.25.0", want: "1.25.0"},
		{raw: "go1.24", want: "1.24"},
		{raw: "go1.24rc1", want: "1.24rc1"},
		{raw: "go1.24beta1", want: "1.24beta1"},
		{raw: "  go1.24.2\n", want: "1.24.2"},
	}
	for _, tc := range validCases {
		got, err := parseGoBuildVersion(tc.raw)
		if err != nil {
			t.Fatalf("parseGoBuildVersion(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("parseGoBuildVersion(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"1.24.2",
		"go",
		"go1",
		"devel go1.25-abc123",
		"go1.24.2; rm -rf /",
		"go1.24.2 extra",
	}
	for _, raw := range invalidCases {
		got, err := parseGoBuildVersion(raw)
		if err == nil {
			t.Fatalf("parseGoBuildVersion(%q) = %q, expected error", raw, got)
		}
	}
}

func TestReadGoVersionFromBinary(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	got, err := readGoVersionFromBinary(exe)
	if err != nil {
		t.Fatalf("readGoVersionFromBinary(%q) unexpected error: %v", exe, err)
	}
	if want, parseErr := parseGoBuildVersion(runtime.Version()); parseErr == nil && got != want {
		t.Fatalf("readGoVersionFromBinary(%q) = %q, want %q", exe, got, want)
	}

	nonGoFile := filepath.Join(t.TempDir(), "not-a-go-binary")
	if writeErr := os.WriteFile(nonGoFile, []byte("hello world"), 0o600); writeErr != nil {
		t.Fatalf("WriteFile: %v", writeErr)
	}
	if _, readErr := readGoVersionFromBinary(nonGoFile); readErr == nil {
		t.Fatalf("expected error reading build info from non-Go file")
	}

	missingFile := filepath.Join(t.TempDir(), "does-not-exist")
	if _, readErr := readGoVersionFromBinary(missingFile); readErr == nil {
		t.Fatalf("expected error reading build info from missing file")
	}
}

func TestInstallGoAndLinter_DefaultMatchesLinterGoVersion(t *testing.T) {
	stubGolangEnv(t)

	var calls []string
	var linterPrefix, linterDir, linterVer string
	var readBinPath string
	var goPrefix, goVer string
	var binPrefix, binSrc, binDst string

	golangInstallLinterToDir = func(prefix, binDir, ver string) {
		calls = append(calls, "installLinter")
		linterPrefix, linterDir, linterVer = prefix, binDir, ver
	}
	golangReadBuildVersion = func(binPath string) (string, error) {
		calls = append(calls, "readBuildVersion")
		readBinPath = binPath
		return "1.24.2", nil
	}
	golangInstallGo = func(prefix, ver string) {
		calls = append(calls, "installGo")
		goPrefix, goVer = prefix, ver
	}
	golangInstallBin = func(prefix, srcBin, dstBin string) {
		calls = append(calls, "installBin")
		binPrefix, binSrc, binDst = prefix, srcBin, dstBin
	}

	if err := installGoAndLinter(testSudoPrefix, "", "v2.5.0"); err != nil {
		t.Fatalf("installGoAndLinter returned unexpected error: %v", err)
	}

	wantCalls := []string{"installLinter", "readBuildVersion", "installGo", "installBin"}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("call order = %v, want %v", calls, wantCalls)
	}
	if linterPrefix != "" || linterDir == "" || linterDir == goBinDir || linterVer != "v2.5.0" {
		t.Fatalf("installLinter got (%q, %q, %q), want temp dir with empty prefix and v2.5.0", linterPrefix, linterDir, linterVer)
	}
	wantTmpBin := filepath.Join(linterDir, golangCiLintBin)
	if readBinPath != wantTmpBin {
		t.Fatalf("readBuildVersion path = %q, want %q", readBinPath, wantTmpBin)
	}
	if goPrefix != testSudoPrefix || goVer != "1.24.2" {
		t.Fatalf("installGo got (%q, %q), want (%q, %q)", goPrefix, goVer, testSudoPrefix, "1.24.2")
	}
	wantDst := filepath.Join(goBinDir, golangCiLintBin)
	if binPrefix != testSudoPrefix || binSrc != wantTmpBin || binDst != wantDst {
		t.Fatalf("installBin got (%q, %q, %q), want (%q, %q, %q)", binPrefix, binSrc, binDst, testSudoPrefix, wantTmpBin, wantDst)
	}
	if _, err := os.Stat(linterDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected temp dir %q to be cleaned up, stat err = %v", linterDir, err)
	}
}

func TestInstallGoAndLinter_ExplicitGoVersion(t *testing.T) {
	stubGolangEnv(t)

	var calls []string
	var goPrefix, goVer string
	var linterPrefix, linterDir, linterVer string

	golangInstallGo = func(prefix, ver string) {
		calls = append(calls, "installGo")
		goPrefix, goVer = prefix, ver
	}
	golangInstallLinterToDir = func(prefix, binDir, ver string) {
		calls = append(calls, "installLinter")
		linterPrefix, linterDir, linterVer = prefix, binDir, ver
	}
	golangReadBuildVersion = func(_ string) (string, error) {
		t.Fatalf("readBuildVersion should not be called when --go-version is explicitly provided")
		return "", nil
	}
	golangInstallBin = func(_, _, _ string) {
		t.Fatalf("installBin should not be called when --go-version is explicitly provided")
	}

	if err := installGoAndLinter(testSudoPrefix, "1.25.1", "v2.5.0"); err != nil {
		t.Fatalf("installGoAndLinter returned unexpected error: %v", err)
	}

	wantCalls := []string{"installGo", "installLinter"}
	if !slices.Equal(calls, wantCalls) {
		t.Fatalf("call order = %v, want %v", calls, wantCalls)
	}
	if goPrefix != testSudoPrefix || goVer != "1.25.1" {
		t.Fatalf("installGo got (%q, %q), want (%q, %q)", goPrefix, goVer, testSudoPrefix, "1.25.1")
	}
	if linterPrefix != testSudoPrefix || linterDir != goBinDir || linterVer != "v2.5.0" {
		t.Fatalf("installLinter got (%q, %q, %q), want (%q, %q, %q)", linterPrefix, linterDir, linterVer, testSudoPrefix, goBinDir, "v2.5.0")
	}
}

func TestInstallGoAndLinter_BuildVersionErrorCleansUpTempDir(t *testing.T) {
	stubGolangEnv(t)

	var tmpDir string
	golangInstallLinterToDir = func(_, binDir, _ string) {
		tmpDir = binDir
	}
	golangReadBuildVersion = func(_ string) (string, error) {
		return "", errors.New("corrupt binary")
	}
	golangInstallGo = func(_, _ string) {
		t.Fatalf("installGo should not be called when build version detection fails")
	}
	golangInstallBin = func(_, _, _ string) {
		t.Fatalf("installBin should not be called when build version detection fails")
	}

	err := installGoAndLinter(testSudoPrefix, "", "")
	if err == nil {
		t.Fatalf("expected error when build version detection fails")
	}
	if tmpDir == "" {
		t.Fatalf("expected temporary directory to have been created")
	}
	if _, statErr := os.Stat(tmpDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected temp dir %q to be cleaned up on error, stat err = %v", tmpDir, statErr)
	}
}

func TestConfigGolangCmd_GoVersionHelp(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigGolangCmd(root)

	flag := golangCmd.Flags().Lookup("go-version")
	if flag == nil {
		t.Fatalf("expected go-version flag to be registered")
	}
	if !strings.Contains(flag.Usage, golangCiLintBin) {
		t.Fatalf("expected go-version usage %q to mention %s", flag.Usage, golangCiLintBin)
	}
}
