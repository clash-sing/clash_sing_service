//go:build windows

package interval

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	helperExeName          = "clash_sing_helper.exe"
	singBoxExeName         = "sing-box.exe"
	libcronetDLLName       = "libcronet.dll"
	deploymentManifestName = "deployment.json"
	deploymentSchema       = 1
)

// DeployedFile 部署清单中的单个文件摘要。
type DeployedFile struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// DeploymentManifest ProgramData 部署清单（与 Dart 侧 DeploymentManifest 对应）。
type DeploymentManifest struct {
	Schema        int                     `json:"schema"`
	HelperVersion string                  `json:"helperVersion"`
	DeployedAt    time.Time               `json:"deployedAt"`
	Files         map[string]DeployedFile `json:"files"`
}

// AssetDeployment 一次部署的结果：目标目录与三个文件的摘要。
type AssetDeployment struct {
	TargetDir string
	Files     map[string]DeployedFile
}

// ReadDeploymentManifest 读取目录下的 deployment.json。
func ReadDeploymentManifest(dir string) (*DeploymentManifest, error) {
	body, err := os.ReadFile(filepath.Join(dir, deploymentManifestName))
	if err != nil {
		return nil, err
	}
	var m DeploymentManifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("解析部署清单失败: %w", err)
	}
	return &m, nil
}

// WriteDeploymentManifest 原子写入 deployment.json。
func WriteDeploymentManifest(dir, helperVersion string, files map[string]DeployedFile) error {
	m := DeploymentManifest{
		Schema:        deploymentSchema,
		HelperVersion: helperVersion,
		DeployedAt:    time.Now().UTC(),
		Files:         files,
	}
	body, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, deploymentManifestName+".tmp")
	if err := os.WriteFile(tmp, body, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, deploymentManifestName)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// sha256File 流式计算文件 sha256。
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// digestFile 返回文件 sha256 与大小。
func digestFile(path string) (DeployedFile, error) {
	hash, err := sha256File(path)
	if err != nil {
		return DeployedFile{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return DeployedFile{}, err
	}
	return DeployedFile{SHA256: hash, Size: info.Size()}, nil
}

// copyFile 用流式复制写入 dst（覆盖已有 .new）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// stageAndSwap 把 sourceDir 下的 names 复制为 .new、校验后换名为正式文件。
// 已存在的目标先改名为 .old（Windows 允许重命名运行中的 exe）。
func stageAndSwap(sourceDir, targetDir string, names []string) (map[string]DeployedFile, error) {
	files := make(map[string]DeployedFile, len(names))
	for _, name := range names {
		src := filepath.Join(sourceDir, name)
		staged := filepath.Join(targetDir, name+".new")
		if err := copyFile(src, staged); err != nil {
			return nil, fmt.Errorf("复制 %s 失败: %w", name, err)
		}
		srcDigest, err := digestFile(src)
		if err != nil {
			return nil, err
		}
		stagedDigest, err := digestFile(staged)
		if err != nil {
			return nil, err
		}
		if srcDigest != stagedDigest {
			return nil, fmt.Errorf("%s 复制校验失败（源 %s / 目标 %s）", name, srcDigest.SHA256, stagedDigest.SHA256)
		}
		files[name] = srcDigest
	}
	for _, name := range names {
		target := filepath.Join(targetDir, name)
		old := target + ".old"
		_ = os.Remove(old)
		if _, err := os.Stat(target); err == nil {
			if err := os.Rename(target, old); err != nil {
				return nil, fmt.Errorf("换名 %s -> .old 失败: %w", name, err)
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		if err := os.Rename(filepath.Join(targetDir, name+".new"), target); err != nil {
			return nil, fmt.Errorf("换名 %s.new -> 正式名失败: %w", name, err)
		}
	}
	return files, nil
}

// DeployWindowsAssets 把三二进制从 config.GetDir() 部署到 prepareDeployDir()，
// 成功后改写 config.Execute 并保存 helper.json；不写部署清单（由 InstallService
// 在服务 Install 成功后写）。
func DeployWindowsAssets(config *Config) (*AssetDeployment, error) {
	sourceDir := config.GetDir()
	targetDir, err := prepareDeployDir()
	if err != nil {
		return nil, err
	}
	names := []string{helperExeName, singBoxExeName, libcronetDLLName}
	files := make(map[string]DeployedFile, len(names))
	if strings.EqualFold(filepath.Clean(sourceDir), filepath.Clean(targetDir)) {
		for _, name := range names {
			d, err := digestFile(filepath.Join(targetDir, name))
			if err != nil {
				return nil, err
			}
			files[name] = d
		}
	} else {
		files, err = stageAndSwap(sourceDir, targetDir, names)
		if err != nil {
			return nil, err
		}
	}
	config.Execute = filepath.Join(targetDir, singBoxExeName)
	if err := SaveConfig(config); err != nil {
		return nil, err
	}
	return &AssetDeployment{TargetDir: targetDir, Files: files}, nil
}

// trustedSingBoxPathIn 读取 exeDir 下的部署清单并校验 sing-box.exe 的摘要/大小/非 reparse。
func trustedSingBoxPathIn(exeDir string) (string, error) {
	manifest, err := ReadDeploymentManifest(exeDir)
	if err != nil {
		return "", fmt.Errorf("读取部署清单失败: %w", err)
	}
	entry, ok := manifest.Files[singBoxExeName]
	if !ok {
		return "", fmt.Errorf("部署清单缺少 %s", singBoxExeName)
	}
	path := filepath.Join(exeDir, singBoxExeName)
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s 不是普通文件", path)
	}
	reparse, err := hasReparsePoint(path)
	if err != nil {
		return "", err
	}
	if reparse {
		return "", fmt.Errorf("%s 是 reparse point", path)
	}
	got, err := digestFile(path)
	if err != nil {
		return "", err
	}
	if got.SHA256 != entry.SHA256 || got.Size != entry.Size {
		return "", fmt.Errorf("%s 与部署清单不一致", path)
	}
	return path, nil
}

// TrustedSingBoxPath 从自身可执行文件目录派生并校验 sing-box.exe。
func TrustedSingBoxPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return trustedSingBoxPathIn(filepath.Dir(exe))
}
