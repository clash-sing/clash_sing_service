//go:build darwin

package interval

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/kardianos/service"
)

func BuildServiceConfig(config Config) *service.Config {
	return &service.Config{
		Name:        config.HelperName,
		DisplayName: config.HelperDisplayName,
		Description: config.HelperDescription,
		Option: map[string]interface{}{
			"RunAtLoad":   true,
			"UserService": false,
		},
	}
}

func IsAccessDeniedError(err error) bool {
	return false
}

func newSingboxCMD(config *Config) *exec.Cmd {
	args := []string{"run", "-c", config.Config, "-D", config.dir}
	return exec.Command(config.Execute, args...)
}

// stopSingboxCMD 停止子进程并等待其真正退出（与 Windows 版语义一致，issue #18）。
// cmd.Wait() 只由本函数内的一个 goroutine 调用；确认退出前不返回成功
func stopSingboxCMD(cmd *exec.Cmd) error {
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		if killErr := killAndWaitDone(cmd, done); killErr != nil {
			return fmt.Errorf("interrupt failed: %v; %v", err, killErr)
		}
		return nil
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return killAndWaitDone(cmd, done)
	}
}

// killAndWaitDone 强杀并等待退出确认；进程已自行退出时视为成功
func killAndWaitDone(cmd *exec.Cmd, done chan error) error {
	select {
	case <-done:
		return nil
	default:
	}
	if err := cmd.Process.Kill(); err != nil {
		return fmt.Errorf("kill failed: %v", err)
	}
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("killed but not exited within 5s")
	}
}

// postSingboxStart macOS 不需要实现：已定 macOS/iOS 走 Apple 原生
// NetworkExtension + libbox 方案（见 workspace 计划），不使用本 helper 机制，
// stub 仅为保持 build.sh 的 darwin 交叉编译目标通过
func postSingboxStart(cmd *exec.Cmd) error {
	return nil
}

// CleanupOrphanSingbox 见 postSingboxStart 注释
func CleanupOrphanSingbox(exePath string) error {
	return nil
}
