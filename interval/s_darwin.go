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
