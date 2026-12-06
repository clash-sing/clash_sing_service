//go:build windows

package interval

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const (
	programDataDirName = "ClashSing"
	programDataBinName = "bin"
)

// pathOwnerAllowed 校验路径 owner；单测可替换。
var pathOwnerAllowed = ownerIsAdminOrSystem

// setDirOwner 设置目录 owner；单测可替换。
var setDirOwner = setOwnerAdministrators

// prepareDeployDir 准备部署目标目录；单测可替换。
var prepareDeployDir = ensureProgramDataBinDir

// ProgramDataBinDir 返回 %ProgramData%\ClashSing\bin。
func ProgramDataBinDir() (string, error) {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("ProgramData 不是绝对路径: %s", base)
	}
	return filepath.Join(base, programDataDirName, programDataBinName), nil
}

// hasReparsePoint 判断路径本身是否带 reparse point 属性（junction / symlink / mount point）。
func hasReparsePoint(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false, err
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0, nil
}

// validateAdminPath 从卷根的下级开始逐级检查路径：已存在组件必须是普通目录、
// 非 reparse point，且 owner 经 pathOwnerAllowed 认可。缺失组件跳过（创建后复验）。
func validateAdminPath(path string) error {
	clean := filepath.Clean(path)
	vol := filepath.VolumeName(clean)
	if vol == "" {
		return fmt.Errorf("路径缺少卷标: %s", clean)
	}
	rest := strings.TrimLeft(strings.TrimPrefix(clean, vol), `\/`)
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("检查路径 %s 失败: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("路径包含 reparse point: %s", cur)
		}
		reparse, err := hasReparsePoint(cur)
		if err != nil {
			return fmt.Errorf("读取路径属性 %s 失败: %w", cur, err)
		}
		if reparse {
			return fmt.Errorf("路径包含 reparse point: %s", cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("路径组件不是目录: %s", cur)
		}
		allowed, err := pathOwnerAllowed(cur)
		if err != nil {
			return fmt.Errorf("检查路径 owner %s 失败: %w", cur, err)
		}
		if !allowed {
			return fmt.Errorf("路径 owner 不受信任: %s", cur)
		}
	}
	return nil
}

// ownerSIDAllowed 只接受 SYSTEM / Administrators；普通用户 owner（即使属于
// Administrators 组）不接受——owner 拥有隐式 WRITE_DAC，可重新授予自己写权限。
func ownerSIDAllowed(owner, systemSid, adminSid *windows.SID) bool {
	if owner == nil {
		return false
	}
	return windows.EqualSid(owner, systemSid) || windows.EqualSid(owner, adminSid)
}

// ownerIsAdminOrSystem 判断 owner 是否为 SYSTEM / Administrators。
func ownerIsAdminOrSystem(path string) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return false, err
	}
	systemSid, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return false, err
	}
	adminSid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false, err
	}
	return ownerSIDAllowed(owner, systemSid, adminSid), nil
}

// runICACLS 执行 icacls；单测可替换。
var runICACLS = func(args ...string) error {
	out, err := exec.Command("icacls", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls 失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// setProgramDataACL 先 /reset 清除显式/继承 ACE，再设置自定义 DACL：
// SYSTEM / Administrators Full，Users RX。仅 /inheritance:r + /grant:r 不会
// 删除已有显式 ACE，必须先用 /reset 重设。
func setProgramDataACL(path string) error {
	if err := runICACLS(path, "/reset"); err != nil {
		return err
	}
	return runICACLS(
		path,
		"/inheritance:r",
		"/grant:r",
		"*S-1-5-18:(OI)(CI)F",
		"*S-1-5-32-544:(OI)(CI)F",
		"*S-1-5-32-545:(OI)(CI)RX",
	)
}

// setOwnerAdministrators 把目录 owner 设为 BUILTIN\Administrators。
func setOwnerAdministrators(path string) error {
	adminSid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	if err := windows.SetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION,
		adminSid,
		nil,
		nil,
		nil,
	); err != nil {
		return fmt.Errorf("设置 %s owner 失败: %w", path, err)
	}
	return nil
}

// ensureProgramDataBinDir 创建并校验 ProgramData 部署目录，设置 owner/ACL。
// 已存在的目录必须先通过严格 owner/reparse 校验（不接管用户预建目录）；
// 新建目录则把 owner 设为 Administrators，保证严格校验通过。
func ensureProgramDataBinDir() (string, error) {
	dir, err := ProgramDataBinDir()
	if err != nil {
		return "", err
	}
	existed := false
	if info, statErr := os.Stat(dir); statErr == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("部署路径不是目录: %s", dir)
		}
		existed = true
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	}
	if existed {
		if err := validateAdminPath(dir); err != nil {
			return "", err
		}
	} else {
		// 创建前校验已存在的最近祖先，避免穿过用户可写 / junction 前缀。
		if err := validateAdminPath(filepath.Dir(dir)); err != nil {
			return "", err
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			return "", fmt.Errorf("创建 ProgramData 目录失败: %w", err)
		}
		for _, p := range []string{filepath.Dir(dir), dir} {
			if err := setDirOwner(p); err != nil {
				return "", err
			}
		}
	}
	// 父目录 ClashSing 与 bin 都收紧：父目录默认继承 ProgramData 的 Users Write，
	// 只收紧 bin 会留下父目录可写面。
	if err := setProgramDataACL(filepath.Dir(dir)); err != nil {
		return "", err
	}
	if err := setProgramDataACL(dir); err != nil {
		return "", err
	}
	if err := validateAdminPath(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// CleanupProgramData 安全清理 ProgramData 部署目录：只删除已知文件与 .old/.new，
// 跳过当前运行的可执行文件；目录为空时移除。路径校验失败返回错误，不递归删除。
func CleanupProgramData() error {
	bin, err := ProgramDataBinDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(bin); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := validateAdminPath(bin); err != nil {
		return err
	}
	self, _ := os.Executable()
	selfClean := ""
	if self != "" {
		selfClean = filepath.Clean(self)
	}
	known := []string{helperExeName, singBoxExeName, libcronetDLLName, deploymentManifestName}
	for _, name := range known {
		for _, variant := range []string{name, name + ".old", name + ".new"} {
			p := filepath.Join(bin, variant)
			if selfClean != "" && strings.EqualFold(filepath.Clean(p), selfClean) {
				continue
			}
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("删除 %s 失败: %w", p, err)
			}
		}
	}
	_ = os.Remove(filepath.Join(bin, deploymentManifestName+".tmp"))
	_ = os.Remove(bin)
	_ = os.Remove(filepath.Dir(bin))
	return nil
}
