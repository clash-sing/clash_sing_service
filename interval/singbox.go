package interval

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

type singbox struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	config *Config
	logger *os.File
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
	s := &singbox{config: config, logger: logger}
	return s, nil
}

func (s *singbox) start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd != nil {
		return errors.New("singbox is running")
	}
	cmd := newSingboxCMD(s.config)
	cmd.Stdout = s.logger
	cmd.Stderr = s.logger
	if err := cmd.Start(); err != nil {
		return err
	}
	// 平台钩子：把子进程生命周期绑定到 helper 进程（Windows 上是 Job Object，见 s_windows.go）。
	// 绑定失败只告警不中断：代理仍可用，极端残留场景由服务启动时的清理兜底
	if err := postSingboxStart(cmd); err != nil {
		log.Println("[HELPER WARNING] post singbox start:", err)
	}
	s.cmd = cmd
	return nil
}

// stopSingboxProcess 指向平台实现 stopSingboxCMD 的包级变量，测试可替换以模拟各停止路径
var stopSingboxProcess = stopSingboxCMD

func (s *singbox) stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmd := s.cmd
	if cmd == nil {
		return nil
	}
	if err := stopSingboxProcess(cmd); err != nil {
		// issue #18③：停止失败保留运行状态并上报错误，不谎报已停止。
		// 等待退出与进程收尸由平台实现独占负责（issue #18②），此处不再 Wait；
		// 兜底：helper 进程退出时 Job Object 会结束残留内核（#19）
		log.Println("[HELPER WARNING] singbox stop failed:", err)
		return err
	}
	s.cmd = nil
	return nil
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
