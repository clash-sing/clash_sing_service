//go:build darwin

package interval

import (
	"fmt"
	"log"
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

// installService 非 Windows 保持既有安装语义：卸载忽略错误、Install 报错、Start 仅记日志。
func installService(config *Config, old service.Service, newService ServiceFactory) error {
	old.Uninstall()
	srv, err := newService()
	if err != nil {
		return err
	}
	if err := srv.Install(); err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper install do start failed:", err)
	}
	return nil
}

func uninstallService(config *Config, srv service.Service) error {
	if err := srv.Stop(); err != nil {
		log.Println("Helper uninstall do stop failed:", err)
	}
	if err := srv.Uninstall(); err != nil && err != service.ErrNotInstalled {
		return err
	}
	return nil
}

func newSingboxCMD(config *Config) *exec.Cmd {
	// --disable-color（issue #22）：禁用日志 ANSI 颜色码，与其余平台保持一致
	// -c stdin：配置经标准输入传入，内容是启动前检查过的那份（见 configcheck.go）
	args := []string{"run", "-c", "stdin", "-D", config.dir, "--disable-color"}
	return exec.Command(config.Execute, args...)
}

// stopSingboxCMD 向子进程送达终止信号并等待运行期 watcher 的退出信号（与 Windows 版语义一致）。
// cmd.Wait() 的归属在 singbox.watch；确认退出前不返回成功
func stopSingboxCMD(cmd *exec.Cmd, exited <-chan struct{}) error {
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		if killErr := killAndWaitDone(cmd, exited); killErr != nil {
			return fmt.Errorf("interrupt failed: %v; %v", err, killErr)
		}
		return nil
	}
	select {
	case <-exited:
		return nil
	case <-time.After(5 * time.Second):
		return killAndWaitDone(cmd, exited)
	}
}

// killAndWaitDone 强杀并等待退出确认；进程已自行退出时视为成功
func killAndWaitDone(cmd *exec.Cmd, exited <-chan struct{}) error {
	select {
	case <-exited:
		return nil
	default:
	}
	if err := cmd.Process.Kill(); err != nil {
		return fmt.Errorf("kill failed: %v", err)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("killed but not exited within 5s")
	}
}

// postSingboxStart macOS 不需要实现：已定 macOS/iOS 走 Apple 原生
// NetworkExtension + libbox 方案，不使用本 helper 机制，
// stub 仅为保持 build.sh 的 darwin 交叉编译目标通过
func postSingboxStart(cmd *exec.Cmd) error {
	return nil
}

// CleanupOrphanSingbox 见 postSingboxStart 注释
func CleanupOrphanSingbox(exePath string) error {
	return nil
}
