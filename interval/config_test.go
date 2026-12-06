package interval

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSetConfigDirOverrideValidation 校验覆盖目录只接受绝对路径且必须已存在。
func TestSetConfigDirOverrideValidation(t *testing.T) {
	if err := SetConfigDirOverride("relative"); err == nil {
		t.Fatal("相对路径应被拒绝")
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := SetConfigDirOverride(missing); err == nil {
		t.Fatal("不存在的目录应被拒绝")
	}
}

// TestReadConfigUsesOverride 校验 ReadConfig 在覆盖目录下读取 helper.json。
func TestReadConfigUsesOverride(t *testing.T) {
	dir := t.TempDir()
	body := `{"execute":"C:\\x\\sing-box.exe","config":"C:\\x\\using_config.json","helperName":"clash_sing_service","helperDisplayName":"d","helperDescription":"d"}`
	if err := os.WriteFile(filepath.Join(dir, "helper.json"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	if err := SetConfigDirOverride(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetConfigDirOverride("") })
	cfg, err := ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GetDir() != dir {
		t.Fatalf("GetDir() = %q, want %q", cfg.GetDir(), dir)
	}
}
