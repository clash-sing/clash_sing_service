//go:build windows

package interval

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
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

// TestEnsureProgramDataBinDirAppliesACLToParentAndBin 校验 ACL 同时覆盖
// ClashSing 父目录与 bin，避免父目录继承 ProgramData 的 Users Write。
func TestEnsureProgramDataBinDirAppliesACLToParentAndBin(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	oldOwner := pathOwnerAllowed
	pathOwnerAllowed = func(string) (bool, error) { return true, nil }
	t.Cleanup(func() { pathOwnerAllowed = oldOwner })

	oldOwnerSetter := setDirOwner
	setDirOwner = func(string) error { return nil }
	t.Cleanup(func() { setDirOwner = oldOwnerSetter })

	var aclPaths []string
	oldRunner := runICACLS
	runICACLS = func(args ...string) error {
		if len(args) > 0 {
			aclPaths = append(aclPaths, args[0])
		}
		return nil
	}
	t.Cleanup(func() { runICACLS = oldRunner })

	dir, err := ensureProgramDataBinDir()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(dir)
	has := func(p string) bool {
		for _, got := range aclPaths {
			if got == p {
				return true
			}
		}
		return false
	}
	if !has(parent) {
		t.Fatalf("父目录 %s 未应用 ACL: %#v", parent, aclPaths)
	}
	if !has(dir) {
		t.Fatalf("bin %s 未应用 ACL: %#v", dir, aclPaths)
	}
}

// TestOwnerSIDAllowedStrict 校验 owner 只接受 SYSTEM / Administrators，
// 当前用户即使属于 Administrators 组也不接受。
func TestOwnerSIDAllowedStrict(t *testing.T) {
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}
	if !ownerSIDAllowed(system, system, admin) {
		t.Fatal("SYSTEM owner 应通过")
	}
	if !ownerSIDAllowed(admin, system, admin) {
		t.Fatal("Administrators owner 应通过")
	}
	if ownerSIDAllowed(user, system, admin) {
		t.Fatal("普通用户 owner 不应通过")
	}
	if ownerSIDAllowed(nil, system, admin) {
		t.Fatal("nil owner 不应通过")
	}
}

// TestSetProgramDataACLResetsThenGrants 校验先 /reset 再设置显式 ACL。
func TestSetProgramDataACLResetsThenGrants(t *testing.T) {
	var calls [][]string
	old := runICACLS
	runICACLS = func(args ...string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { runICACLS = old })

	if err := setProgramDataACL(`C:\ProgramData\ClashSing\bin`); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("icacls 调用次数 = %d, want 2（reset + grant）", len(calls))
	}
	if !strings.Contains(strings.Join(calls[0], " "), "/reset") {
		t.Fatalf("第一次调用应包含 /reset: %#v", calls[0])
	}
	grants := strings.Join(calls[1], " ")
	for _, want := range []string{
		"*S-1-5-18:(OI)(CI)F",
		"*S-1-5-32-544:(OI)(CI)F",
		"*S-1-5-32-545:(OI)(CI)RX",
	} {
		if !strings.Contains(grants, want) {
			t.Fatalf("grant 参数缺少 %s: %#v", want, calls[1])
		}
	}
}
