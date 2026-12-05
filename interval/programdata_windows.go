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

// ownerIsAdminOrSystem 判断 owner 是否为 SYSTEM / Administrators，或当前用户
// 且当前 token 拥有 Administrators 成员资格（覆盖提权安装器/helper 建目录的场景）。
func ownerIsAdminOrSystem(path string) (bool, error) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return false, err
	}
	if owner == nil {
		return false, nil
	}
	systemSid, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return false, err
	}
	adminSid, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false, err
	}
	if windows.EqualSid(owner, systemSid) || windows.EqualSid(owner, adminSid) {
		return true, nil
	}
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return false, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return false, err
	}
	if !windows.EqualSid(owner, user.User.Sid) {
		return false, nil
	}
	return token.IsMember(adminSid)
}

// setProgramDataACL 用 SID 重置目录 DACL：SYSTEM / Administrators Full，Users RX。
func setProgramDataACL(path string) error {
	out, err := exec.Command(
		"icacls", path,
		"/inheritance:r",
		"/grant:r",
		"*S-1-5-18:(OI)(CI)F",
		"*S-1-5-32-544:(OI)(CI)F",
		"*S-1-5-32-545:(OI)(CI)RX",
	).CombinedOutput()
	if err != nil {
		return fmt.Errorf("设置 ProgramData ACL 失败: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ensureProgramDataBinDir 创建并校验 ProgramData 部署目录，设置 ACL。
func ensureProgramDataBinDir() (string, error) {
	dir, err := ProgramDataBinDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("创建 ProgramData 目录失败: %w", err)
	}
	if err := validateAdminPath(dir); err != nil {
		return "", err
	}
	if err := setProgramDataACL(dir); err != nil {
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
