//go:build windows

package interval

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// killAndWait 强杀子进程并回收，避免测试失败时残留 ping 进程
func killAndWait(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// waitProcessExit 断言子进程在 timeout 内退出，超时即 fail
func waitProcessExit(t *testing.T, cmd *exec.Cmd, timeout time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatalf("%s 内子进程(pid=%d)未退出", timeout, cmd.Process.Pid)
	}
}

// waitFor 轮询等待条件成立
func waitFor(cond func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// 验证 issue #19 的修复机制：KILL_ON_JOB_CLOSE 的 Job 句柄关闭后，
// 内核应自动终止 Job 内全部子进程——等价于 helper 进程崩溃时内核关闭其持有的全部句柄
func TestKillOnCloseJobTerminatesChildOnHandleClose(t *testing.T) {
	job, err := newKillOnCloseJob()
	if err != nil {
		t.Fatalf("newKillOnCloseJob: %v", err)
	}

	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动子进程: %v", err)
	}
	defer killAndWait(cmd)

	// os.Process 不导出内部句柄，按 PID 打开（AssignProcessToJobObject 要求的访问权限）
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatalf("OpenProcess: %v", err)
	}
	defer windows.CloseHandle(proc)

	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		t.Fatalf("AssignProcessToJobObject: %v", err)
	}

	// 关闭 Job 句柄，模拟 helper 进程死亡（进程结束时内核会关闭其全部句柄）
	if err := windows.CloseHandle(job); err != nil {
		t.Fatalf("CloseHandle: %v", err)
	}

	waitProcessExit(t, cmd, 10*time.Second)
}

// 验证 issue #19 的兜底防御：按可执行文件完整路径清理残留的 sing-box 进程
func TestCleanupOrphanSingboxKillsLeftoverProcess(t *testing.T) {
	// 复制测试二进制到临时目录当作「残留的假 sing-box」：路径唯一，不会误杀其它进程
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	body, err := os.ReadFile(exe)
	if err != nil {
		t.Fatalf("读取测试二进制: %v", err)
	}
	fake := filepath.Join(t.TempDir(), "fake-singbox.exe")
	if err := os.WriteFile(fake, body, 0755); err != nil {
		t.Fatalf("复制测试二进制: %v", err)
	}

	cmd := exec.Command(fake, "-test.run=^TestOrphanSleepHelper$")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动假 sing-box: %v", err)
	}

	// 等假 sing-box 就绪（能查询到其完整可执行路径）
	pid := uint32(cmd.Process.Pid)
	if !waitFor(func() bool {
		return strings.EqualFold(processImagePath(pid), fake)
	}, 10*time.Second) {
		killAndWait(cmd)
		t.Fatalf("假 sing-box(pid=%d)未就绪", pid)
	}

	if err := CleanupOrphanSingbox(fake); err != nil {
		killAndWait(cmd)
		t.Fatalf("CleanupOrphanSingbox: %v", err)
	}

	// 假 sing-box 本会休眠 30 秒，10 秒内退出只能是被清理逻辑结束掉的
	waitProcessExit(t, cmd, 10*time.Second)
}

// TestOrphanSleepHelper 在测试进程内不做任何事：
// 只在被复制出去充当假 sing-box 子进程时（GO_WANT_HELPER_PROCESS=1）休眠常驻
func TestOrphanSleepHelper(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
}

// 验证 issue #19 的主修复：子进程启动后被加入随 helper 进程存活的单例 Job Object
func TestPostSingboxStartBindsProcessToJob(t *testing.T) {
	cmd := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动子进程: %v", err)
	}
	defer killAndWait(cmd)

	if err := postSingboxStart(cmd); err != nil {
		t.Fatalf("postSingboxStart: %v", err)
	}

	job, err := getJobObject()
	if err != nil {
		t.Fatalf("getJobObject: %v", err)
	}
	if !jobContainsPID(t, job, cmd.Process.Pid) {
		t.Fatalf("子进程(pid=%d)未被加入 Job Object", cmd.Process.Pid)
	}

	// 第二次启动（复用单例 Job）也应成功，对应 helper 内 stop 后再次 start 的场景
	cmd2 := exec.Command("ping", "-n", "30", "127.0.0.1")
	if err := cmd2.Start(); err != nil {
		t.Fatalf("启动第二个子进程: %v", err)
	}
	defer killAndWait(cmd2)
	if err := postSingboxStart(cmd2); err != nil {
		t.Fatalf("postSingboxStart 第二次: %v", err)
	}
	if !jobContainsPID(t, job, cmd2.Process.Pid) {
		t.Fatalf("第二个子进程(pid=%d)未被加入 Job Object", cmd2.Process.Pid)
	}
}

// TestMain 拦截「run」首参：本测试二进制被 newSingboxCMD 当作假 sing-box 拉起时
// （参数固定为 run -c <config> -D <dir>），休眠常驻模拟内核进程直到被结束
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run" {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// newFakeSingbox 起一个假 sing-box（TestMain 拦截 run 参数后常驻休眠）并构建 singbox 实例
func newFakeSingbox(t *testing.T) *singbox {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	config := &Config{
		Execute: exe,
		Config:  filepath.Join(dir, "using_config.json"),
		dir:     dir,
	}
	s, err := newSingbox(config)
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	// LIFO：先结束子进程、再关日志句柄，TempDir 才能清理
	t.Cleanup(func() { s.logger.Close() })
	if err := s.start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	return s
}

// 验证 issue #18②：stopSingboxCMD 返回 nil 意味着子进程已确认退出
func TestStopSingboxCMDConfirmsProcessExit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	cmd := newSingboxCMD(&Config{Execute: exe, Config: filepath.Join(dir, "using_config.json"), dir: dir})
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer killAndWait(cmd)
	pid := uint32(cmd.Process.Pid)
	if !waitFor(func() bool { return processImagePath(pid) != "" }, 10*time.Second) {
		t.Fatalf("假 sing-box(pid=%d)未就绪", pid)
	}

	if err := stopSingboxCMD(cmd); err != nil {
		t.Fatalf("stopSingboxCMD: %v", err)
	}
	if !waitFor(func() bool { return processImagePath(pid) == "" }, 5*time.Second) {
		t.Fatalf("stopSingboxCMD 返回 nil 后进程(pid=%d)仍存活", pid)
	}
}

// 验证 issue #18③：停止失败时保留运行状态、返回错误，不谎报已停止
func TestSingboxStopKeepsRunningStateOnFailure(t *testing.T) {
	s := newFakeSingbox(t)
	defer killAndWait(s.cmd)

	orig := stopSingboxProcess
	stopSingboxProcess = func(*exec.Cmd) error { return errors.New("force kill failed") }
	defer func() { stopSingboxProcess = orig }()

	if err := s.stop(); err == nil {
		t.Fatal("停止失败时 stop() 应返回错误")
	}
	if !s.isRunning() {
		t.Fatal("停止失败后应保留运行状态（s.cmd 不清空）")
	}
	// 旧进程未确认退出前不允许抢跑新进程
	if err := s.start(); err == nil {
		t.Fatal("停止失败后 start() 应被拒绝")
	}
}

// 验证 issue #18③ 反向：确认停止后状态清空，可再次启动
func TestSingboxStopClearsStateOnSuccess(t *testing.T) {
	s := newFakeSingbox(t)
	defer killAndWait(s.cmd)

	orig := stopSingboxProcess
	stopSingboxProcess = func(*exec.Cmd) error { return nil }
	defer func() { stopSingboxProcess = orig }()

	if err := s.stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if s.isRunning() {
		t.Fatal("确认停止后应清空运行状态")
	}
	if err := s.start(); err != nil {
		t.Fatalf("停止后应能再次启动: %v", err)
	}
	defer killAndWait(s.cmd) // 第二个假 sing-box
}

// jobProcessIdList 对应 Win32 的 JOBOBJECT_BASIC_PROCESS_ID_LIST（x/sys/windows 未提供）
type jobProcessIdList struct {
	NumberOfAssignedProcesses uint32
	NumberOfProcessIdsInList  uint32
	ProcessIdList             [4]uintptr
}

// jobContainsPID 查询 Job 当前包含的进程列表，判断 pid 是否在内
func jobContainsPID(t *testing.T, job windows.Handle, pid int) bool {
	t.Helper()
	var list jobProcessIdList
	if err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectBasicProcessIdList,
		uintptr(unsafe.Pointer(&list)),
		uint32(unsafe.Sizeof(list)),
		nil,
	); err != nil {
		t.Fatalf("QueryInformationJobObject: %v", err)
	}
	for _, p := range list.ProcessIdList[:list.NumberOfProcessIdsInList] {
		if p == uintptr(pid) {
			return true
		}
	}
	return false
}
