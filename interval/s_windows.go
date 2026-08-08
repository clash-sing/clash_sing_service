//go:build windows

package interval

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/kardianos/service"
)

func BuildServiceConfig(config Config) *service.Config {
	return &service.Config{
		Name:        config.HelperName,
		DisplayName: config.HelperDisplayName,
		Description: config.HelperDescription,
		Option: map[string]interface{}{
			"StartType":   "automatic",
			"OnFailure":   "restart",
			"Interactive": true,
			"RunAs":       "LocalSystem",
		},
	}
}

func IsAccessDeniedError(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.ERROR_ACCESS_DENIED
	}
	return false
}

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procAttachConsole            = kernel32.NewProc("AttachConsole")
	procFreeConsole              = kernel32.NewProc("FreeConsole")
	procSetConsoleCtrlHandler    = kernel32.NewProc("SetConsoleCtrlHandler")
	procGenerateConsoleCtrlEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
)

const (
	CREATE_NEW_CONSOLE = 0x00000010
	CTRL_C_EVENT       = 0
	CTRL_BREAK_EVENT   = 1
)

func newSingboxCMD(config *Config) *exec.Cmd {
	args := []string{"run", "-c", config.Config, "-D", config.dir}
	cmd := exec.Command(config.Execute, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: CREATE_NEW_CONSOLE,
		HideWindow:    true,
	}
	return cmd
}

func stopSingboxCMD(cmd *exec.Cmd) error {
	pid := cmd.Process.Pid
	if err := sendCtrlBreak(pid); err != nil {
		return forceKill(pid)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case <-done:
		return nil
	case <-time.After(5 * time.Second):
		return forceKill(pid)
	}
}

func sendCtrlBreak(pid int) error {
	r1, _, err := procAttachConsole.Call(uintptr(pid))
	if r1 == 0 {
		if err.(syscall.Errno) == 5 {
			return nil
		}
		return fmt.Errorf("AttachConsole failed: %v", err)
	}
	defer procFreeConsole.Call()
	procSetConsoleCtrlHandler.Call(0, 1)
	defer procSetConsoleCtrlHandler.Call(0, 0)
	r1, _, err = procGenerateConsoleCtrlEvent.Call(CTRL_BREAK_EVENT, uintptr(pid))
	if r1 == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent failed: %v", err)
	}
	return nil
}
func forceKill(pid int) error {
	killCmd := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return killCmd.Run()
}
