//go:build windows

package interval

import (
	"os"
	"path/filepath"
	"testing"
)

// writeThreeFakeBinaries 在 dir 写入三个固定内容的假二进制，供部署测试复用。
func writeThreeFakeBinaries(t *testing.T, dir string) {
	t.Helper()
	for name, body := range map[string]string{
		helperExeName:    "helper",
		singBoxExeName:   "singbox",
		libcronetDLLName: "cronet",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// mustDigest 计算文件摘要，失败即终止测试。
func mustDigest(t *testing.T, path string) DeployedFile {
	t.Helper()
	d, err := digestFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDeployWindowsAssetsCopiesAndRewritesExecute(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeThreeFakeBinaries(t, src)
	cfg := &Config{
		Execute: filepath.Join(src, singBoxExeName), Config: filepath.Join(src, "using_config.json"),
		dir: src, HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	old := prepareDeployDir
	prepareDeployDir = func() (string, error) { return dst, nil }
	t.Cleanup(func() { prepareDeployDir = old })

	if _, err := DeployWindowsAssets(cfg); err != nil {
		t.Fatal(err)
	}
	wantExecute := filepath.Join(dst, singBoxExeName)
	if cfg.Execute != wantExecute {
		t.Fatalf("Execute = %q, want %q", cfg.Execute, wantExecute)
	}
	for _, name := range []string{helperExeName, singBoxExeName, libcronetDLLName} {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Fatalf("目标缺少 %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, deploymentManifestName)); !os.IsNotExist(err) {
		t.Fatal("DeployWindowsAssets 不应写清单（由 InstallService 在 Install 成功后写）")
	}
}

func TestTrustedSingBoxPathInRejectsTampering(t *testing.T) {
	dir := t.TempDir()
	singBox := filepath.Join(dir, singBoxExeName)
	if err := os.WriteFile(singBox, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	files := map[string]DeployedFile{singBoxExeName: mustDigest(t, singBox)}
	if err := WriteDeploymentManifest(dir, "0.3.0", files); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedSingBoxPathIn(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(singBox, []byte("tampered"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := trustedSingBoxPathIn(dir); err == nil {
		t.Fatal("哈希不一致应被拒绝")
	}
}
