//go:build linux

package interval

import (
	"os"
	"os/exec"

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

func stopSingboxCMD(cmd *exec.Cmd) error {
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		return cmd.Process.Kill()
	}
	return nil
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
