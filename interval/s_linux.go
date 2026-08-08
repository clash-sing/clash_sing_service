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
