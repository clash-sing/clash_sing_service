package interval

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// openAppend 以与生产一致的方式（O_APPEND）打开日志文件
func openAppend(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		t.Fatalf("打开日志文件失败: %v", err)
	}
	return f
}

func readAll(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取日志文件失败: %v", err)
	}
	return string(b)
}

// chunk 生成带唯一头尾标记的定长日志块（396 字节）
func chunk(id string) []byte {
	return []byte(id + "\n" + strings.Repeat("x", 390) + "\n")
}

// 超过上限触发重建：最旧内容被丢弃、最近内容保留、留下截断标记、文件缩回 keep 附近
func TestCappedWriterRebuildKeepsTailOverCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	f := openAppend(t, path)
	defer f.Close()
	// resync 间隔设大，确保本用例只验证本地计数路径
	w := newCappedWriter(f, 1000, 500, 100<<20)

	for _, p := range [][]byte{chunk("ID-A"), chunk("ID-B"), chunk("ID-C")} {
		if _, err := w.Write(p); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}

	body := readAll(t, path)
	if strings.Contains(body, "ID-A") {
		t.Errorf("重建后最旧的块应被丢弃，但仍含 ID-A")
	}
	if !strings.Contains(body, "ID-C") {
		t.Errorf("重建应保留最近内容，但丢失了 ID-C")
	}
	if !strings.Contains(body, "truncated") {
		t.Errorf("重建应留下截断标记行，实际内容: %q", body)
	}
	if fi, err := os.Stat(path); err != nil {
		t.Fatalf("Stat 失败: %v", err)
	} else if fi.Size() > 700 {
		t.Errorf("重建后文件应≤keep+标记(约700)，实际 %d 字节", fi.Size())
	}
}

// 打开即检查存量：历史遗留的超限文件（如 60MB 旧日志）在构造时立即重建
func TestCappedWriterShrinksOversizedFileOnOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	old := []byte("OLD-HEAD\n" + strings.Repeat("o", 3000) + "\nOLD-TAIL\n")
	if err := os.WriteFile(path, old, 0644); err != nil {
		t.Fatalf("预置存量文件失败: %v", err)
	}
	f := openAppend(t, path)
	defer f.Close()

	_ = newCappedWriter(f, 1000, 500, 100<<20)

	body := readAll(t, path)
	if strings.Contains(body, "OLD-HEAD") {
		t.Errorf("存量重建应丢弃头部，但仍含 OLD-HEAD")
	}
	if !strings.Contains(body, "OLD-TAIL") {
		t.Errorf("存量重建应保留尾部 OLD-TAIL")
	}
	if fi, _ := os.Stat(path); fi.Size() > 700 {
		t.Errorf("存量重建后文件应≤keep+标记(约700)，实际 %d 字节", fi.Size())
	}
}

// 未超限不做任何动作：内容原样追加、无截断标记
func TestCappedWriterNoRebuildUnderCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	f := openAppend(t, path)
	defer f.Close()
	w := newCappedWriter(f, 1000, 500, 100<<20)

	if _, err := w.Write([]byte("line1\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	if _, err := w.Write([]byte("line2\n")); err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	if got, want := readAll(t, path), "line1\nline2\n"; got != want {
		t.Errorf("未超限时内容应原样保留，got %q want %q", got, want)
	}
}

// 并发写（对应 stdout/stderr 两个拷贝协程）不死锁、不失控，重建后体积有界
func TestCappedWriterConcurrentWritesBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	f := openAppend(t, path)
	defer f.Close()
	w := newCappedWriter(f, 500, 200, 100<<20)

	var wg sync.WaitGroup
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				if _, err := w.Write([]byte(strings.Repeat("y", 50) + "\n")); err != nil {
					t.Errorf("并发写入失败: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()

	if fi, _ := os.Stat(path); fi.Size() > 1000 {
		t.Errorf("并发写满后文件应有界(≤1000)，实际 %d 字节", fi.Size())
	}
}

// 外部追加（对应 CLI 与服务共写 .helper.log）：本地计数吸收他进程写入后触发重建
func TestCappedWriterResyncsForeignAppends(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	f := openAppend(t, path)
	defer f.Close()
	w := newCappedWriter(f, 1000, 500, 100) // resync 每 100 字节

	if _, err := w.Write([]byte("LOCAL-HEAD\n" + strings.Repeat("a", 50) + "\n")); err != nil {
		t.Fatalf("本地写入失败: %v", err)
	}
	// 模拟另一进程直接追加超限内容：不经 w 的计数
	g, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		t.Fatalf("外部句柄打开失败: %v", err)
	}
	if _, err := g.Write([]byte("FOREIGN-HEAD\n" + strings.Repeat("z", 3000) + "\nFOREIGN-TAIL\n")); err != nil {
		t.Fatalf("外部写入失败: %v", err)
	}
	_ = g.Close()

	// 本地再写 60 字节，累计越过 resync 间隔 → Stat 校准发现文件已超限 → 重建
	if _, err := w.Write([]byte(strings.Repeat("b", 59) + "\n")); err != nil {
		t.Fatalf("本地写入失败: %v", err)
	}

	body := readAll(t, path)
	if strings.Contains(body, "LOCAL-HEAD") {
		t.Errorf("重建应丢弃旧头部 LOCAL-HEAD")
	}
	if !strings.Contains(body, "FOREIGN-TAIL") {
		t.Errorf("重建应保留尾部 FOREIGN-TAIL")
	}
	if fi, _ := os.Stat(path); fi.Size() > 800 {
		t.Errorf("外部追加触发重建后文件应有界(≤800)，实际 %d 字节", fi.Size())
	}
}
