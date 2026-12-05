//go:build windows

package interval

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestProgramDataBinDirUsesEnv 校验 ProgramData 根来自环境变量。
func TestProgramDataBinDirUsesEnv(t *testing.T) {
	base := t.TempDir()
	t.Setenv("ProgramData", base)
	got, err := ProgramDataBinDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "ClashSing", "bin")
	if got != want {
		t.Fatalf("ProgramDataBinDir() = %q, want %q", got, want)
	}
}

// TestValidateAdminPathRejectsReparsePoint 校验 junction 被路径真实性检查拒绝。
func TestValidateAdminPathRejectsReparsePoint(t *testing.T) {
	root, target := t.TempDir(), t.TempDir()
	link := filepath.Join(root, "link")
	if err := exec.Command("cmd", "/c", "mklink", "/J", link, target).Run(); err != nil {
		t.Skipf("mklink /J 不可用: %v", err)
	}
	old := pathOwnerAllowed
	pathOwnerAllowed = func(string) (bool, error) { return true, nil }
	t.Cleanup(func() { pathOwnerAllowed = old })
	if err := validateAdminPath(link); err == nil {
		t.Fatal("junction 应被拒绝")
	}
}
