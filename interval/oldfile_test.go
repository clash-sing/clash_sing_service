package interval

import (
	"os"
	"path/filepath"
	"testing"
)

// CleanupStaleOldFile 的回归测试：覆盖存在/不存在/父目录缺失三种输入。
func TestCleanupStaleOldFile(t *testing.T) {
	t.Run("old 文件存在时删除并返回 nil", func(t *testing.T) {
		dir := t.TempDir()
		exePath := filepath.Join(dir, "clash_sing_helper.exe")
		oldFile := exePath + ".old"
		if err := os.WriteFile(oldFile, []byte("旧二进制残留"), 0644); err != nil {
			t.Fatalf("准备 .old 文件失败: %v", err)
		}
		if err := CleanupStaleOldFile(exePath); err != nil {
			t.Fatalf("期望返回 nil, 实际: %v", err)
		}
		if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
			t.Fatalf("期望 .old 已被删除, stat 结果: %v", err)
		}
	})

	t.Run("old 文件不存在时返回 nil", func(t *testing.T) {
		dir := t.TempDir()
		exePath := filepath.Join(dir, "clash_sing_helper.exe")
		if err := CleanupStaleOldFile(exePath); err != nil {
			t.Fatalf("期望返回 nil, 实际: %v", err)
		}
	})

	t.Run("父目录不存在的虚构路径返回 nil", func(t *testing.T) {
		fake := filepath.Join(t.TempDir(), "nope", "clash_sing_helper.exe")
		if err := CleanupStaleOldFile(fake); err != nil {
			t.Fatalf("期望返回 nil, 实际: %v", err)
		}
	})
}
