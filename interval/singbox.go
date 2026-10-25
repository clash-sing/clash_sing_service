package interval

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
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

func (s *singbox) stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmd := s.cmd
	if cmd == nil {
		return nil
	}
	s.cmd = nil
	if err := stopSingboxCMD(cmd); err != nil {
		log.Println("[HELPER WARNING] singbox stop failed:", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-done:
		return nil
	case <-time.After(5000):
		return nil
	}
}

func (s *singbox) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil
}

func (s *singbox) restart() error {
	if s.isRunning() {
		if err := s.stop(); err != nil {
			log.Println("[HELPER WARNING] singbox restart:", err)
		}
	}
	return s.start()
}
