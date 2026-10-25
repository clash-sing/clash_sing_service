//go:build linux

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
			"Restart": "always",
			"User":    "root",
			"RunAs":   "root",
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

// postSingboxStart 非 Windows 平台暂无实现：
// Linux 由 systemd 默认的 KillMode=control-group 在服务重启时回收 cgroup 内残留进程
func postSingboxStart(cmd *exec.Cmd) error {
	return nil
}

// CleanupOrphanSingbox 非 Windows 平台暂无实现，见 postSingboxStart 注释
func CleanupOrphanSingbox(exePath string) error {
	return nil
}
