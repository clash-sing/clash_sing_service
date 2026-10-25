package interval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// tailWriter 保留最近约 4KB 输出，供异常退出诊断（issue #17：失败原因透出）
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

const tailMaxBytes = 4096

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > tailMaxBytes {
		w.buf = w.buf[len(w.buf)-tailMaxBytes:]
	}
	w.mu.Unlock()
	return len(p), nil
}

func (w *tailWriter) reset() {
	w.mu.Lock()
	w.buf = nil
	w.mu.Unlock()
}

func (w *tailWriter) snapshot() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

type singbox struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	config  *Config
	logger  *os.File
	tail    *tailWriter
	exited  chan struct{}
	waitErr error
}

func newSingbox(config *Config) (*singbox, error) {
	logger, err := os.OpenFile(
		filepath.Join(config.dir, ".helper-sing-box.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND,
		0644,
	)
	if err != nil {
		return nil, err
	}
	s := &singbox{config: config, logger: logger, tail: &tailWriter{}}
	return s, nil
}

// readyProbeTimeout 就绪探测（clash api 拨号）总超时；包级变量便于测试缩短
var readyProbeTimeout = 10 * time.Second

// stopSingboxProcess 指向平台实现 stopSingboxCMD 的包级变量，测试可替换以模拟各停止路径
var stopSingboxProcess = stopSingboxCMD

// watch 独占 cmd.Wait()（issue #17①：此前启动后无人 Wait，内核退出后状态一直谎报 running）：
// 进程退出后如实清空运行状态并 close(exited) 通知就绪等待与停止路径，同时记录退出原因与输出尾部
func (s *singbox) watch(cmd *exec.Cmd, exited chan struct{}) {
	err := cmd.Wait()
	s.mu.Lock()
	mine := s.cmd == cmd
	if mine {
		s.cmd = nil
		s.waitErr = err
		s.exited = nil
	}
	s.mu.Unlock()
	close(exited)
	if mine {
		log.Printf("[HELPER] sing-box exited: %v; recent output: %s", err, s.tail.snapshot())
	}
}

// exitError 组装进程退出错误（退出错误 + 最近输出），供 start 失败原因透出给 App
func (s *singbox) exitError() error {
	s.mu.Lock()
	err := s.waitErr
	s.mu.Unlock()
	return fmt.Errorf("sing-box exited: %v; recent output: %s", err, s.tail.snapshot())
}

func (s *singbox) start() error {
	s.mu.Lock()
	if s.cmd != nil {
		s.mu.Unlock()
		return errors.New("singbox is running")
	}
	s.tail.reset()
	cmd := newSingboxCMD(s.config)
	cmd.Stdout = io.MultiWriter(s.logger, s.tail)
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		s.mu.Unlock()
		return err
	}
	// 平台钩子：把子进程生命周期绑定到 helper 进程（Windows 上是 Job Object，见 s_windows.go）。
	// 绑定失败只告警不中断：代理仍可用，极端残留场景由服务启动时的清理兜底
	if err := postSingboxStart(cmd); err != nil {
		log.Println("[HELPER WARNING] post singbox start:", err)
	}
	exited := make(chan struct{})
	s.cmd = cmd
	s.exited = exited
	s.mu.Unlock()
	go s.watch(cmd, exited)

	// 就绪门禁（issue #17②）：此前拉起即报成功，配置错误秒退时 App 仍显示已连接。
	// 未就绪/秒退/超时都返回带真实原因的错误，并清理半启动进程
	if err := s.waitReady(exited); err != nil {
		_ = s.stop()
		return err
	}
	return nil
}

func (s *singbox) stop() error {
	s.mu.Lock()
	cmd := s.cmd
	exited := s.exited
	s.mu.Unlock()
	if cmd == nil || exited == nil {
		return nil
	}
	if err := stopSingboxProcess(cmd, exited); err != nil {
		// issue #18③：停止失败保留运行状态并上报错误，不谎报已停止。
		// Wait/收尸由运行期 watcher 独占负责（issue #17①/#18②）；
		// 兜底：helper 进程退出时 Job Object 会结束残留内核（#19）
		log.Println("[HELPER WARNING] singbox stop failed:", err)
		return err
	}
	return nil // watcher 已确认退出并清空状态
}

func (s *singbox) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil
}

func (s *singbox) restart() error {
	if s.isRunning() {
		if err := s.stop(); err != nil {
			// 旧进程未确认退出，不能抢跑新进程去抢 TUN/端口（issue #18）
			log.Println("[HELPER WARNING] singbox restart stop failed:", err)
			return err
		}
	}
	return s.start()
}

// waitReady 等 sing-box 真正就绪（issue #17②）：
// 配置启用 clash api → 轮询拨号直到可连才算就绪；未启用 → 存活 2 秒即视为就绪。
// 等待期间进程退出 → 返回带最近输出的错误；超时 → 返回错误
func (s *singbox) waitReady(exited <-chan struct{}) error {
	addr, hasAPI := clashAPIAddr(s.config.Config)
	deadline := time.Now().Add(readyProbeTimeout)
	for {
		select {
		case <-exited:
			return s.exitError()
		default:
		}
		if !hasAPI {
			// 原生配置可能没有 clash api：无可探测端点，存活 2 秒即认为就绪
			time.Sleep(2 * time.Second)
			select {
			case <-exited:
				return s.exitError()
			default:
			}
			return nil
		}
		if conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("sing-box ready probe timeout: clash api (%s) not reachable within %s", addr, readyProbeTimeout)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// clashAPIAddr 从 sing-box 配置解析 clash api 监听地址（external_controller）；
// 配置缺失或无该字段时 ok=false
func clashAPIAddr(path string) (string, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var cfg struct {
		Experimental *struct {
			ClashAPI *struct {
				ExternalController string `json:"external_controller"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		return "", false
	}
	if cfg.Experimental == nil || cfg.Experimental.ClashAPI == nil ||
		cfg.Experimental.ClashAPI.ExternalController == "" {
		return "", false
	}
	addr := cfg.Experimental.ClashAPI.ExternalController
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	return addr, true
}
