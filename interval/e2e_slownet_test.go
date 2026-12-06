//go:build windows

package interval

// 端到端「弱网首连」模拟（issue #21①）：真实 sing-box + 本地慢速 HTTP 服务器，
// 复现「remote rule-set 下载慢 → clash api 晚就绪 → 就绪门禁窗口内不可达」的完整时序。
// 时序依据（sing-box 1.14 源码）：remote rule-set 首连无缓存时在 StartContext 里
// 同步阻塞下载（route/rule/rule_set_remote.go 的 s.fetch(ctx, true)），发生在
// clash api 监听（StartStateStarted 阶段）之前——下载期间进程健康但 clash api 不可达。
//
// 依赖工作区布局（flutter_sing_box assets 内置真 sing-box.exe），默认跳过，显式开启：
//
//	SLOWNET_E2E=1 go test ./interval/ -run TestE2ESlowNetworkFirstConnect -v
//
// 旧实现（readyProbeTimeout 10s + 超时杀进程）在本场景下 start 会阻塞 10 秒后失败，
// 并把正在下载的健康内核杀掉——正是 #21 报告的「重连死循环」。

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// dialOK 探测 addr 是否可拨通（300ms 超时，与生产 waitReady 一致）
func dialOK(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func TestE2ESlowNetworkFirstConnect(t *testing.T) {
	if os.Getenv("SLOWNET_E2E") != "1" {
		t.Skip("设 SLOWNET_E2E=1 启用端到端弱网首连模拟（依赖工作区内真 sing-box.exe）")
	}

	// 定位工作区内的真实 sing-box（本文件位于 <workspace>/clash_sing_service/interval/）
	_, thisFile, _, _ := runtime.Caller(0)
	singboxExe := filepath.Join(filepath.Dir(thisFile), "..", "..",
		"flutter_sing_box", "assets", "windows", "amd64", "sing-box.exe")
	if _, err := os.Stat(singboxExe); err != nil {
		t.Fatalf("未找到真 sing-box（期望工作区布局 %s）: %v", singboxExe, err)
	}

	// 本地慢速服务器：延迟 5 秒（> readyWaitTimeout 默认 2 秒）才返回合法 source 格式规则集，
	// 精确模拟「弱网下载慢」——sing-box 启动期间会同步等待这个响应
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"rules":[{"domain":["example.com"]}]}`))
	}))
	defer slowSrv.Close()

	// 最小可跑配置：remote rule-set（source 格式，无 cache_file → 首连必下载）+ clash api
	dir := t.TempDir()
	apiAddr := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	cfgPath := filepath.Join(dir, "slownet_config.json")
	cfgJSON := fmt.Sprintf(`{
		"log": {"level": "warn"},
		"inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": %d}],
		"outbounds": [{"type": "direct", "tag": "direct"}],
		"route": {
			"final": "direct",
			"rules": [{"rule_set": ["slow-rs"], "outbound": "direct"}],
			"rule_set": [{
				"tag": "slow-rs", "type": "remote", "format": "source",
				"url": "%s", "download_detour": "direct"
			}]
		},
		"experimental": {"clash_api": {"external_controller": "%s"}}
	}`, freeTCPPort(t), slowSrv.URL, apiAddr)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0644); err != nil {
		t.Fatalf("写测试配置: %v", err)
	}

	// 真内核走生产的启动前检查，交给内核的是检查后的内容（TestMain 默认换成了原样读取）
	loadSingboxConfig = loadCheckedConfig
	t.Cleanup(func() { loadSingboxConfig = os.ReadFile })

	s, err := newSingbox(&Config{Execute: singboxExe, Config: cfgPath, dir: dir})
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	// 弱网首连：下载 5 秒 > 窗口 2 秒。start 应在窗口内按「启动中」返回成功，
	// 而非等满下载（旧实现会阻塞 10 秒后失败并杀掉正在下载的健康内核）
	begin := time.Now()
	if err := s.start(); err != nil {
		t.Fatalf("弱网首连应按启动中成功返回（真 sing-box 输出: %v）", err)
	}
	if elapsed := time.Since(begin); elapsed >= 4*time.Second {
		t.Fatalf("start 应在等待窗口(~2s)内返回而非等满下载(5s)，实际 %v", elapsed)
	}
	if !s.isRunning() {
		t.Fatal("start 返回后真 sing-box 必须仍在运行")
	}
	// 此刻 clash api 应尚未就绪（规则集仍在「慢速下载」），证明返回的是「启动中」
	if dialOK(apiAddr) {
		t.Fatal("此刻 clash api 不应已就绪（5 秒慢速下载未完成）")
	}

	// 下载完成后真 sing-box 应自行就绪，无需任何外部干预
	if !waitFor(func() bool { return dialOK(apiAddr) }, 20*time.Second) {
		t.Fatal("慢速下载完成后 clash api 应自行就绪（真 sing-box 最终启动成功）")
	}

	// 收尾：正常停止真 sing-box（顺带回归真实进程的停止路径）
	if err := s.stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if s.isRunning() {
		t.Fatal("stop 后应确认进程退出")
	}
}
