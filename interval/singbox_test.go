package interval

import (
	"strings"
	"testing"
)

// issue #22：启动失败透出的错误需可读——剥掉 sing-box 日志里的 ANSI 终端颜色码，
// 且只取最后一条 FATAL/ERROR 行（完整原始输出由 watch() 记入 helper 日志）。
// summarizeTail 是纯函数，本文件不带平台标签，任意平台可跑。
func TestSummarizeTail(t *testing.T) {
	t.Run("带颜色码的真实 FATAL 输出，剥码后取该行", func(t *testing.T) {
		// issue #22 复现样本（ESC 即 \x1b，端口号换成占位符）
		in := "\x1b[31mFATAL\x1b[0m[0000] start service: start inbound: start inbound/mixed[mixed]: listen tcp 127.0.0.1:7890: bind: address already in use\n"
		want := "FATAL[0000] start service: start inbound: start inbound/mixed[mixed]: listen tcp 127.0.0.1:7890: bind: address already in use"
		if got := summarizeTail(in); got != want {
			t.Fatalf("应剥掉 ANSI 码并保留 FATAL 行:\n got: %q\nwant: %q", got, want)
		}
	})

	t.Run("多行输出取最后一条 FATAL", func(t *testing.T) {
		in := strings.Join([]string{
			"INFO[0000] sing-box started (1.14.1)",
			"\x1b[31mFATAL\x1b[0m[0001] first fatal",
			"\x1b[31mFATAL\x1b[0m[0002] second fatal",
		}, "\n")
		if got := summarizeTail(in); got != "FATAL[0002] second fatal" {
			t.Fatalf("应取最后一条 FATAL，实际: %q", got)
		}
	})

	t.Run("无 FATAL 时取最后一条 ERROR", func(t *testing.T) {
		in := "INFO[0000] started\n\x1b[31mERROR\x1b[0m[0003] inbound error\nINFO[0004] done"
		if got := summarizeTail(in); got != "ERROR[0003] inbound error" {
			t.Fatalf("应取最后一条 ERROR，实际: %q", got)
		}
	})

	t.Run("假内核格式 FATAL: 前缀同样匹配", func(t *testing.T) {
		in := "FATAL: fake start failure\n"
		if got := summarizeTail(in); got != "FATAL: fake start failure" {
			t.Fatalf("应兼容 FATAL: 前缀格式，实际: %q", got)
		}
	})

	t.Run("无 FATAL/ERROR 时回退剥码后的完整输出", func(t *testing.T) {
		in := "\x1b[32mINFO\x1b[0m[0000] core started\npanic: something wrong\n"
		want := "INFO[0000] core started\npanic: something wrong"
		if got := summarizeTail(in); got != want {
			t.Fatalf("应回退为剥码后的完整输出:\n got: %q\nwant: %q", got, want)
		}
	})

	t.Run("空输出返回空串", func(t *testing.T) {
		if got := summarizeTail(""); got != "" {
			t.Fatalf("空输入应返回空串，实际: %q", got)
		}
	})
}
