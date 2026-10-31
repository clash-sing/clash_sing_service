package interval

import (
	"fmt"
	"io"
	"os"
	"sync"
)

// 日志封顶默认值：单文件上限与重建时保留的尾部大小。
// 依据实测：重度使用日 sing-box INFO 级日志约 4~14 MB/天，10 MB 可覆盖绝大多数整天
const (
	LogCapMaxBytes  = 10 << 20 // 10 MB
	LogCapKeepBytes = 2 << 20  // 2 MB
	// logResyncEvery 本地计数与真实文件大小的校准间隔：
	// 多进程以 O_APPEND 共写同一日志（CLI 与常驻服务），彼此的写入互不可见，
	// 每写约 1 MB 校准一次，把外部追加吸收进本地计数，避免封顶失灵
	logResyncEvery = 1 << 20
)

// CappedWriter 包装以 O_APPEND 打开的日志文件：累计写入超过 max 后把文件重建为
// 只保留最近 keep 字节（读尾部 → 截断 → 回写）。适用于无控制台的服务进程日志，
// 防止长期运行的追加式日志无限增长。
type CappedWriter struct {
	mu          sync.Mutex
	f           *os.File
	max         int64
	keep        int64
	resyncEvery int64
	n           int64 // 本地累计写入字节数（周期性用文件真实大小校准）
	nextResync  int64
}

func newCappedWriter(f *os.File, max, keep, resyncEvery int64) *CappedWriter {
	w := &CappedWriter{f: f, max: max, keep: keep, resyncEvery: resyncEvery}
	if fi, err := f.Stat(); err == nil {
		w.n = fi.Size()
	}
	w.nextResync = w.n + w.resyncEvery
	// 存量超限（如历史遗留的几十 MB 旧日志）在打开时立即重建
	if w.n >= w.max {
		w.rebuildLocked()
	}
	return w
}

func (w *CappedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.f.Write(p)
	w.n += int64(n)
	// 到达校准间隔（或本地已超限）时以文件真实大小为准，吸收其他进程的追加
	if w.n >= w.nextResync || w.n >= w.max {
		if fi, statErr := w.f.Stat(); statErr == nil {
			w.n = fi.Size()
		}
		w.nextResync = w.n + w.resyncEvery
	}
	if w.n >= w.max {
		w.rebuildLocked()
	}
	return n, err
}

// rebuildLocked 把文件重建为只保留最近 keep 字节：另开只读句柄读尾部 → 经独立句柄截断为 0 →
// 经 O_APPEND 句柄回写（自动落到新文件尾）→ 追加截断标记行。
// 截断不能用 w.f 自己：Windows 上 Go 的 O_APPEND 句柄仅持有 FILE_APPEND_DATA、
// 无 FILE_WRITE_DATA，SetEndOfFile(Truncate) 会报 Access is denied，必须另开
// O_WRONLY|O_TRUNC 句柄（打开即截断）。
// 全程 best-effort：任何失败都静默放弃本次重建、不影响写入——封顶失败不能断流日志；
// 且不得调用 log 包：本 writer 可能正是 log 输出的目的地，会无限递归。
// 与其他进程并发时的竞态（截断后、回写前对方追加）最多导致尾部排在其后，可接受。
func (w *CappedWriter) rebuildLocked() {
	fi, err := w.f.Stat()
	if err != nil {
		return
	}
	size := fi.Size()
	if size <= w.keep {
		// 不足保留量（可能已被别的进程重建过）：只校准计数
		w.n = size
		w.nextResync = w.n + w.resyncEvery
		return
	}
	tail := make([]byte, w.keep)
	rf, err := os.Open(w.f.Name())
	if err != nil {
		return
	}
	defer rf.Close()
	if _, err := rf.ReadAt(tail, size-w.keep); err != nil && err != io.EOF {
		return
	}
	tf, err := os.OpenFile(w.f.Name(), os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return
	}
	_ = tf.Close()
	n, err := w.f.Write(tail)
	w.n = int64(n)
	if err != nil {
		return
	}
	marker := fmt.Appendf(nil, "[HELPER] log truncated: kept last %d bytes (cap %d)\n", n, w.max)
	mn, _ := w.f.Write(marker)
	w.n += int64(mn)
	w.nextResync = w.n + w.resyncEvery
}

// NewCappedWriter 以默认上限（10 MB / 保留 2 MB / 每 1 MB 校准）包装日志文件
func NewCappedWriter(f *os.File) *CappedWriter {
	return newCappedWriter(f, LogCapMaxBytes, LogCapKeepBytes, logResyncEvery)
}
