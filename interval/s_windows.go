//go:build windows

package interval

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/kardianos/service"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func BuildServiceConfig(config Config) *service.Config {
	cfg := &service.Config{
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
	if isProgramDataExecute(config.Execute) {
		if bin, err := ProgramDataBinDir(); err == nil {
			cfg.Executable = filepath.Join(bin, helperExeName)
			cfg.Arguments = []string{"service", "-dir", config.GetDir()}
		}
	}
	return cfg
}

// isProgramDataExecute 判断 execute 是否位于 ProgramData 部署目录。
func isProgramDataExecute(path string) bool {
	bin, err := ProgramDataBinDir()
	if err != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(filepath.Dir(path)), filepath.Clean(bin))
}

var (
	validateTarget     = validateServiceTarget
	stopServiceTimeout = 30 * time.Second
	installRetryDelay  = 500 * time.Millisecond
	installRetryCount  = 6
)

var serviceNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

// ValidateServiceName 限制服务名安全字符集与长度，避免借提权操作任意系统服务。
func ValidateServiceName(name string) error {
	if !serviceNamePattern.MatchString(name) {
		return fmt.Errorf("非法服务名: %q", name)
	}
	return nil
}

var (
	productHelperImagePattern     = regexp.MustCompile(`(?i)\\users\\[^\\]+\\appdata\\local\\com\.clashsing\\.*clash_sing_helper\.exe`)
	programDataHelperImagePattern = regexp.MustCompile(`(?i)\\programdata\\clashsing\\bin\\clash_sing_helper\.exe`)
)

// isKnownHelperImagePath 判断服务的 ImagePath 是否为本产品 helper：任意用户的
// %LOCALAPPDATA%\com.clashsing\...\clash_sing_helper.exe 或 ProgramData 部署路径。
// 允许跨用户 profile 迁移/卸载旧服务。
func isKnownHelperImagePath(binPath string) bool {
	return productHelperImagePattern.MatchString(binPath) ||
		programDataHelperImagePattern.MatchString(binPath)
}

// validateServiceTarget 校验同名服务确实属于本产品（ImagePath 指向本产品 helper）。
func validateServiceTarget(srv service.Service, config *Config) error {
	_, err := srv.Status()
	if errors.Is(err, service.ErrNotInstalled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("查询服务状态失败: %w", err)
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接 SCM 失败: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(config.HelperName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("打开服务失败: %w", err)
	}
	defer s.Close()
	cfg, err := s.Config()
	if err != nil {
		return fmt.Errorf("读取服务配置失败: %w", err)
	}
	if isKnownHelperImagePath(cfg.BinaryPathName) {
		return nil
	}
	return fmt.Errorf("服务 %s 的 ImagePath 不属于本产品，拒绝操作: %s", config.HelperName, cfg.BinaryPathName)
}

// killServiceProcess 强杀服务进程（Job Object 会连带结束 sing-box）。
func killServiceProcess(name string) error {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(scm)
	svcName, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	h, err := windows.OpenService(scm, svcName, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(h)
	var status windows.SERVICE_STATUS_PROCESS
	var needed uint32
	if err := windows.QueryServiceStatusEx(
		h, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed,
	); err != nil {
		return err
	}
	pid := int(status.ProcessId)
	if pid == 0 || pid == os.Getpid() {
		return nil
	}
	cmd := exec.Command("taskkill", "/F", "/PID", strconv.Itoa(pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

// stopOldService 停止并卸载旧服务；返回 Uninstall 错误（已不存在视为成功）。
func stopOldService(old service.Service, config *Config) error {
	status, err := old.Status()
	if errors.Is(err, service.ErrNotInstalled) {
		return nil
	}
	if err == nil && status == service.StatusRunning {
		if err := StopWithTimeout(old, stopServiceTimeout); err != nil {
			log.Printf("[HELPER WARNING] 停止旧服务失败，尝试强杀: %v", err)
			_ = killServiceProcess(config.HelperName)
			_ = StopWithTimeout(old, stopServiceTimeout)
		}
	}
	if err := old.Uninstall(); err != nil {
		// kardianos Windows Uninstall 对不存在服务返回普通 error（"is not installed"），
		// 不是 service.ErrNotInstalled；按已不存在处理，保证后续 cleanup 仍执行。
		if errors.Is(err, service.ErrNotInstalled) ||
			strings.Contains(strings.ToLower(err.Error()), "not installed") {
			return nil
		}
		return err
	}
	return nil
}

// installWithRetry 处理 SCM marked-for-deletion 竞态：DeleteService 后立即 Install 可能失败。
func installWithRetry(srv service.Service) error {
	var lastErr error
	for i := 0; i < installRetryCount; i++ {
		if err := srv.Install(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < installRetryCount-1 {
			time.Sleep(installRetryDelay)
		}
	}
	return lastErr
}

func installLegacy(newService ServiceFactory) error {
	srv, err := newService()
	if err != nil {
		return err
	}
	if err := installWithRetry(srv); err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper install do start failed:", err)
	}
	return nil
}

// rollbackExecute 把 helper.json 的 execute 回滚到暂存 sing-box。
func rollbackExecute(config *Config) {
	config.Execute = filepath.Join(config.GetDir(), singBoxExeName)
	if err := SaveConfig(config); err != nil {
		log.Printf("[HELPER WARNING] 回滚 execute 失败: %v", err)
	}
}

func installService(config *Config, old service.Service, newService ServiceFactory) error {
	if err := ValidateServiceName(config.HelperName); err != nil {
		return err
	}
	if err := validateTarget(old, config); err != nil {
		return err
	}
	if err := stopOldService(old, config); err != nil {
		log.Printf("[HELPER WARNING] 卸载旧服务失败，继续尝试部署: %v", err)
	}

	deployment, err := DeployWindowsAssets(config)
	if err != nil {
		log.Printf("[HELPER WARNING] ProgramData 部署失败，回退旧布局: %v", err)
		rollbackExecute(config)
		return installLegacy(newService)
	}
	srv, err := newService()
	if err != nil {
		log.Printf("[HELPER WARNING] 创建部署服务失败，回退旧布局: %v", err)
		rollbackExecute(config)
		return installLegacy(newService)
	}
	if err := installWithRetry(srv); err != nil {
		log.Printf("[HELPER WARNING] 安装部署服务失败，回退旧布局: %v", err)
		rollbackExecute(config)
		return installLegacy(newService)
	}
	if err := WriteDeploymentManifest(deployment.TargetDir, Version, deployment.Files); err != nil {
		log.Printf("[HELPER WARNING] 写部署清单失败: %v", err)
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper install do start failed:", err)
	}
	return nil
}

func uninstallService(config *Config, srv service.Service) error {
	if err := ValidateServiceName(config.HelperName); err != nil {
		return err
	}
	if err := validateTarget(srv, config); err != nil {
		return err
	}
	if err := stopOldService(srv, config); err != nil {
		log.Println("Helper uninstall failed:", err)
		return err
	}
	if err := CleanupProgramData(); err != nil {
		log.Printf("[HELPER WARNING] 清理 ProgramData 失败: %v", err)
	}
	return nil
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
	// --disable-color（issue #22）：sing-box 日志默认带 ANSI 终端颜色码且写管道也不例外，
	// 启动失败透出原始输出时 App 会显示乱码控制字符；服务场景本就无终端，禁用之
	// -c stdin：配置经标准输入传入，内容是启动前检查过的那份（见 configcheck.go）
	args := []string{"run", "-c", "stdin", "-D", config.dir, "--disable-color"}
	cmd := exec.Command(config.Execute, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: CREATE_NEW_CONSOLE,
		HideWindow:    true,
	}
	return cmd
}

// stopSingboxCMD 向子进程送达终止信号并等待运行期 watcher 的退出信号（exited）。
// cmd.Wait() 的归属在 singbox.watch（issue #17①/#18②），本函数只负责信号与等待确认；
// 任何路径都以确认退出为成功，全部失败时返回错误（issue #18③）
func stopSingboxCMD(cmd *exec.Cmd, exited <-chan struct{}) error {
	pid := cmd.Process.Pid
	if err := sendCtrlBreak(pid); err != nil {
		return forceKillAndWait(pid, exited)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(5 * time.Second):
		// 优雅停止超时，强杀并确认退出
		return forceKillAndWait(pid, exited)
	}
}

// forceKillAndWait 强杀子进程并等待退出信号，确认退出才算成功
func forceKillAndWait(pid int, exited <-chan struct{}) error {
	select {
	case <-exited:
		return nil // 进程已退出（如自行崩溃），无需强杀
	default:
	}
	if err := forceKill(pid); err != nil {
		return fmt.Errorf("force kill pid=%d failed: %v", pid, err)
	}
	select {
	case <-exited:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("pid=%d force killed but not exited within 5s", pid)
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

// ---- issue #19：sing-box 子进程生命周期绑定与残留清理 ----

var (
	jobOnce sync.Once
	job     windows.Handle
	jobErr  error
)

// newKillOnCloseJob 创建设置 JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE 的 Job Object：
// 最后一个指向它的句柄关闭时，内核自动终止 Job 内全部进程
func newKillOnCloseJob() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("CreateJobObject failed: %v", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("SetInformationJobObject failed: %v", err)
	}
	return h, nil
}

// getJobObject 返回随 helper 进程存活的单例 Job Object。
// 句柄从不显式关闭：helper 因任何原因（崩溃、taskkill /F）退出时，内核关闭其全部句柄，
// 触发 KILL_ON_JOB_CLOSE，Job 内所有 sing-box 子进程随之终止，不再残留后台占用 TUN 和端口
func getJobObject() (windows.Handle, error) {
	jobOnce.Do(func() {
		job, jobErr = newKillOnCloseJob()
	})
	return job, jobErr
}

// postSingboxStart 把刚启动的 sing-box 子进程加入单例 Job Object（issue #19 主修复）
func postSingboxStart(cmd *exec.Cmd) error {
	h, err := getJobObject()
	if err != nil {
		return err
	}
	// os.Process 不导出内部句柄，按 PID 打开（AssignProcessToJobObject 要求的访问权限）
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("OpenProcess failed: %v", err)
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(h, proc); err != nil {
		return fmt.Errorf("AssignProcessToJobObject failed: %v", err)
	}
	return nil
}

// CleanupOrphanSingbox 按可执行文件完整路径查找并强制结束残留的 sing-box 进程（issue #19 兜底防御），
// 覆盖旧版本 helper 崩溃遗留、Job 绑定失败等 Job Object 机制失效的场景；
// 只按完整路径精确匹配，不会误杀用户自建的其它同名 sing-box
func CleanupOrphanSingbox(exePath string) error {
	if exePath == "" {
		return nil
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return fmt.Errorf("CreateToolhelp32Snapshot failed: %v", err)
	}
	defer windows.CloseHandle(snapshot)

	selfPID := uint32(os.Getpid())
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	err = windows.Process32First(snapshot, &entry)
	for ; err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == selfPID {
			continue
		}
		if !strings.EqualFold(processImagePath(entry.ProcessID), exePath) {
			continue
		}
		if err := forceKill(int(entry.ProcessID)); err != nil {
			log.Printf("[HELPER WARNING] cleanup orphan sing-box (pid=%d) failed: %v", entry.ProcessID, err)
		} else {
			log.Printf("[HELPER] cleanup orphan sing-box (pid=%d) done", entry.ProcessID)
		}
	}
	return nil
}

// processImagePath 查询进程可执行文件的完整路径；无法打开或查询失败（系统进程等）返回空串
func processImagePath(pid uint32) string {
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(proc)
	var buf [1024]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(proc, 0, &buf[0], &size); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:size])
}
