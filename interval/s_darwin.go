//go:build darwin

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

func stopSingboxCMD(cmd *exec.Cmd) error {
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// postSingboxStart 非 Windows 平台暂无实现：
// macOS 上 helper 崩溃后 sing-box 同样可能残留（launchd 不回收孤儿进程），待后续跟进（issue #19）
func postSingboxStart(cmd *exec.Cmd) error {
	return nil
}

// CleanupOrphanSingbox 非 Windows 平台暂无实现，见 postSingboxStart 注释
func CleanupOrphanSingbox(exePath string) error {
	return nil
}
