//go:build windows

package interval

import (
	"os"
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

// TestCleanupProgramDataDeletesKnownFilesOnly 校验只删已知文件、保留未知文件；
// 未知文件移除后空目录可被清理。
func TestCleanupProgramDataDeletesKnownFilesOnly(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	bin := filepath.Join(root, "ClashSing", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	known := []string{helperExeName, singBoxExeName, libcronetDLLName, deploymentManifestName}
	for _, name := range known {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, helperExeName+".old"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(bin, "keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	oldOwner := pathOwnerAllowed
	pathOwnerAllowed = func(string) (bool, error) { return true, nil }
	t.Cleanup(func() { pathOwnerAllowed = oldOwner })

	if err := CleanupProgramData(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("未知文件不应被删除")
	}
	for _, name := range known {
		if _, err := os.Stat(filepath.Join(bin, name)); !os.IsNotExist(err) {
			t.Fatalf("%s 应被删除", name)
		}
	}
	if _, err := os.Stat(filepath.Join(bin, helperExeName+".old")); !os.IsNotExist(err) {
		t.Fatal("已知文件的 .old 应被删除")
	}

	// 移除未知文件后，清理应能移除空目录。
	if err := os.Remove(keep); err != nil {
		t.Fatal(err)
	}
	if err := CleanupProgramData(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bin); !os.IsNotExist(err) {
		t.Fatal("空部署目录应被移除")
	}
}
