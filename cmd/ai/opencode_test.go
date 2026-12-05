package ai

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spf13/cobra"
)

func TestConfigOpenCodeCmd(t *testing.T) {
	root := &cobra.Command{Use: "icon"}
	ConfigOpenCodeCmd(root)

	cmd, _, err := root.Find([]string{"opencode"})
	if err != nil {
		t.Fatalf("expected opencode command to be registered: %v", err)
	}
	if cmd.Name() != "opencode" {
		t.Fatalf("expected command name opencode, got %q", cmd.Name())
	}
	if !slices.Contains(cmd.Aliases, "oc") {
		t.Fatalf("expected alias oc in %v", cmd.Aliases)
	}

	for _, flagName := range []string{"install", "uninstall", "config", "bin-dir"} {
		if cmd.Flags().Lookup(flagName) == nil {
			t.Fatalf("expected flag %q to be registered", flagName)
		}
	}
}

func TestLinkOpenCodeBinary_CreatesParentAndSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, ".opencode", "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, ".local", "bin")
	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	dstBin := filepath.Join(binDir, "opencode")
	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_ReplacesExistingFile(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("new-binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	dstBin := filepath.Join(binDir, "opencode")
	if err := os.WriteFile(dstBin, []byte("stale-copy"), 0o600); err != nil {
		t.Fatalf("write stale copy: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_ReplacesStaleSymlink(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("new-binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	dstBin := filepath.Join(binDir, "opencode")
	if err := os.Symlink(filepath.Join(tmpDir, "missing", "old"), dstBin); err != nil {
		t.Fatalf("create stale symlink: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	target, err := os.Readlink(dstBin)
	if err != nil {
		t.Fatalf("expected symlink at %s: %v", dstBin, err)
	}
	if target != srcBin {
		t.Fatalf("expected symlink target %q, got %q", srcBin, target)
	}
}

func TestLinkOpenCodeBinary_MissingSource(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "does-not-exist")
	binDir := filepath.Join(tmpDir, "bin")

	if err := linkOpenCodeBinary(srcBin, binDir); err == nil {
		t.Fatalf("expected error when source binary does not exist")
	}
}

func TestLinkOpenCodeBinary_SourceIsDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src-dir")
	if err := os.MkdirAll(srcBin, 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, filepath.Join(tmpDir, "bin")); err == nil {
		t.Fatalf("expected error when source path is a directory")
	}
}

func TestLinkOpenCodeBinary_SelfLinkGuard(t *testing.T) {
	tmpDir := t.TempDir()
	binDir := filepath.Join(tmpDir, ".opencode", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}
	srcBin := filepath.Join(binDir, "opencode")
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("expected self-link guard to succeed as no-op, got: %v", err)
	}

	info, err := os.Lstat(srcBin)
	if err != nil {
		t.Fatalf("expected srcBin to remain intact: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("expected srcBin to remain a regular file, not a symlink")
	}
}

func TestLinkOpenCodeBinary_DestinationIsDirectory(t *testing.T) {
	tmpDir := t.TempDir()
	srcBin := filepath.Join(tmpDir, "src", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	dstDir := filepath.Join(binDir, "opencode")
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatalf("mkdir dst dir: %v", err)
	}

	if err := linkOpenCodeBinary(srcBin, binDir); err == nil {
		t.Fatalf("expected error when destination path is a directory")
	}
}

func TestUninstallOpenCode(t *testing.T) {
	tmpDir := t.TempDir()
	opencodeDir := filepath.Join(tmpDir, ".opencode")
	srcBin := filepath.Join(opencodeDir, "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(srcBin), 0o700); err != nil {
		t.Fatalf("mkdir src dir: %v", err)
	}
	if err := os.WriteFile(srcBin, []byte("binary"), 0o600); err != nil {
		t.Fatalf("write src bin: %v", err)
	}

	binDir := filepath.Join(tmpDir, ".local", "bin")
	if err := linkOpenCodeBinary(srcBin, binDir); err != nil {
		t.Fatalf("linkOpenCodeBinary failed: %v", err)
	}

	if err := uninstallOpenCode(opencodeDir, binDir); err != nil {
		t.Fatalf("uninstallOpenCode failed: %v", err)
	}

	if _, err := os.Lstat(filepath.Join(binDir, "opencode")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected symlink to be removed, got err=%v", err)
	}
	if _, err := os.Stat(opencodeDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected opencodeDir to be removed, got err=%v", err)
	}

	// Idempotent when already absent.
	if err := uninstallOpenCode(opencodeDir, binDir); err != nil {
		t.Fatalf("expected idempotent uninstallOpenCode, got: %v", err)
	}
}
