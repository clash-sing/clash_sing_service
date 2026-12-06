//go:build windows

package interval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

// ─── 假 sing-box：测试二进制经 TestMain 复用自身模拟内核行为 ───

// fakeConfig 假 sing-box 配置：Die=秒退；Hang=有地址但不监听；
// DelayListenS=延迟 N 秒后才监听 clash api（模拟弱网首连：sing-box 的 clash api 在面板/规则集下载完后才 listen）；
// clash api 地址采用与生产解析一致的嵌套结构 experimental.clash_api.external_controller
type fakeConfig struct {
	Die          bool              `json:"die,omitempty"`
	Hang         bool              `json:"hang,omitempty"`
	DelayListenS int               `json:"delay_listen_s,omitempty"`
	Experimental *fakeExperimental `json:"experimental,omitempty"`
}

type fakeExperimental struct {
	ClashAPI *fakeClashAPI `json:"clash_api,omitempty"`
}

type fakeClashAPI struct {
	ExternalController string `json:"external_controller,omitempty"`
}

// withClashAPI 构造带 clash api 地址的假配置
func withClashAPI(addr string) fakeConfig {
	return fakeConfig{Experimental: &fakeExperimental{ClashAPI: &fakeClashAPI{ExternalController: addr}}}
}

// TestMain 拦截「run」首参：被 newSingboxCMD 拉起时按 -c 配置模拟 sing-box——
// die → 打印 FATAL 后以退出码 1 结束（模拟配置错误秒退）；
// external_controller 且非 hang → 监听该地址后常驻（模拟就绪成功）；否则直接常驻
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "run" {
		runFakeSingbox()
		os.Exit(0)
	}
	// 假配置带 die / hang 等控制字段，启动前检查会拒绝；这里改成原样读取，
	// 检查本身由 configcheck_test.go 与 TestSingboxStartRejectsUncheckedConfig 覆盖
	loadSingboxConfig = os.ReadFile
	os.Exit(m.Run())
}

func runFakeSingbox() {
	cfgPath := ""
	for i := 1; i < len(os.Args)-1; i++ {
		if os.Args[i] == "-c" {
			cfgPath = os.Args[i+1]
		}
	}
	var cfg fakeConfig
	var body []byte
	var err error
	if cfgPath == "stdin" {
		body, err = io.ReadAll(os.Stdin)
	} else {
		body, err = os.ReadFile(cfgPath)
	}
	if err == nil {
		_ = json.Unmarshal(body, &cfg)
	}
	if cfg.Die {
		fmt.Println("FATAL: fake start failure")
		os.Exit(1)
	}
	addr := ""
	if cfg.Experimental != nil && cfg.Experimental.ClashAPI != nil {
		addr = cfg.Experimental.ClashAPI.ExternalController
	}
	if !cfg.Hang && addr != "" {
		if strings.HasPrefix(addr, ":") {
			addr = "127.0.0.1" + addr
		}
		// 弱网首连模拟：先「下载」N 秒，之后才监听（对应真实 sing-box 面板/规则集下载完才 listen）
		if cfg.DelayListenS > 0 {
			time.Sleep(time.Duration(cfg.DelayListenS) * time.Second)
		}
		if ln, err := net.Listen("tcp", addr); err == nil {
			defer ln.Close()
		}
	}
	time.Sleep(60 * time.Second)
}

// writeFakeConfig 在 dir 写入假 sing-box 配置并返回路径
func writeFakeConfig(t *testing.T, dir string, cfg fakeConfig) string {
	t.Helper()
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal fake config: %v", err)
	}
	path := filepath.Join(dir, "using_config.json")
	if err := os.WriteFile(path, body, 0644); err != nil {
		t.Fatalf("write fake config: %v", err)
	}
	return path
}

// freeTCPPort 取一个当前空闲的本地端口（先占后放）
func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freeTCPPort: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// newFakeSingbox 起一个「监听 clash api 即就绪」的假 sing-box 并完成就绪通过的 start
func newFakeSingbox(t *testing.T) *singbox {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	config := &Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, withClashAPI(fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)))),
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

// ─── issue #19：Job Object 生命周期绑定 ───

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

// ─── issue #18：停止路径 ───

// 验证 issue #18②：stopSingboxCMD 返回 nil 意味着子进程已确认退出
func TestStopSingboxCMDConfirmsProcessExit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	cmd := newSingboxCMD(&Config{Execute: exe, Config: writeFakeConfig(t, dir, fakeConfig{}), dir: dir})
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer killAndWait(cmd)
	pid := uint32(cmd.Process.Pid)
	if !waitFor(func() bool { return processImagePath(pid) != "" }, 10*time.Second) {
		t.Fatalf("假 sing-box(pid=%d)未就绪", pid)
	}

	// 与生产一致的 Wait 归属：goroutine 独占 Wait，进程退出后 close(exited)
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	if err := stopSingboxCMD(cmd, exited); err != nil {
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
	stopSingboxProcess = func(*exec.Cmd, <-chan struct{}) error { return errors.New("force kill failed") }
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

// 验证 issue #18③ 反向：真实停止确认退出后状态清空，可再次启动
func TestSingboxStopClearsStateOnSuccess(t *testing.T) {
	s := newFakeSingbox(t)
	defer killAndWait(s.cmd)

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

// ─── issue #17：启动假成功与运行期退出感知 ───

// 验证 issue #17①②：内核秒退时 start 返回带真实原因的错误，状态如实为 stopped
func TestSingboxStartFailsWhenCoreExitsImmediately(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	config := &Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, fakeConfig{Die: true}),
		dir:     dir,
	}
	s, err := newSingbox(config)
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	err = s.start()
	if err == nil {
		t.Fatal("内核秒退时 start() 应返回错误（此前拉起即报成功）")
	}
	if s.isRunning() {
		t.Fatal("内核秒退后状态应如实为 stopped")
	}
	// 错误应透出 sing-box 的真实输出，供 App 展示失败原因
	if !strings.Contains(err.Error(), "FATAL: fake start failure") {
		t.Fatalf("错误应包含内核输出，实际: %v", err)
	}
}

// 验证 issue #17②：clash api 可连（就绪）后 start 才返回成功
func TestSingboxStartSucceedsWhenClashAPIReady(t *testing.T) {
	s := newFakeSingbox(t) // newFakeSingbox 内的 start 已含就绪门禁
	defer killAndWait(s.cmd)
	if !s.isRunning() {
		t.Fatal("就绪启动后应处于运行状态")
	}
}

// 验证 issue #21①：进程存活但 clash api 迟迟不可达（弱网首连：面板/规则集下载阻塞 listen，
// sing-box 的 clash api 在启动最后阶段才监听）→ 等待窗口到时应按「启动中」成功返回，不得终止进程
func TestSingboxStartSucceedsWhenClashAPINotReachableButRunning(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	hangCfg := withClashAPI(fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t)))
	hangCfg.Hang = true
	config := &Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, hangCfg),
		dir:     dir,
	}
	s, err := newSingbox(config)
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	// 缩短等待窗口，避免测试等满生产默认时长
	orig := readyWaitTimeout
	readyWaitTimeout = time.Second
	defer func() { readyWaitTimeout = orig }()

	if err := s.start(); err != nil {
		t.Fatalf("进程存活但 clash api 未就绪时应按启动中成功返回（#21①弱网场景）: %v", err)
	}
	if !s.isRunning() {
		t.Fatal("窗口到时进程仍存活，不得终止进程（弱网下它终将就绪，杀掉会导致重连死循环）")
	}
	cmd := s.cmd
	defer killAndWait(cmd)
}

// 验证 issue #21① 完整时序（弱网首连）：clash api 延迟 N 秒才监听（下载耗时）时，
// start 应在等待窗口内按「启动中」快速返回成功（此刻 clash api 确实尚未就绪）、进程存活，
// 随后自行完成就绪——旧实现在同样时序下会等满超时、杀掉健康进程，造成重连死循环
func TestSingboxStartReturnsEarlyWhenClashAPIDelayedLikeSlowNetwork(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	addr := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	cfg := withClashAPI(addr)
	cfg.DelayListenS = 3 // 「下载」3 秒后才监听，明显大于等待窗口
	config := &Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, cfg),
		dir:     dir,
	}
	s, err := newSingbox(config)
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	orig := readyWaitTimeout
	readyWaitTimeout = time.Second
	defer func() { readyWaitTimeout = orig }()

	begin := time.Now()
	if err := s.start(); err != nil {
		t.Fatalf("弱网首连应按启动中成功返回: %v", err)
	}
	if elapsed := time.Since(begin); elapsed >= 2*time.Second {
		t.Fatalf("start 应在等待窗口(~1s)内返回，而非等满下载耗时(3s)，实际 %v", elapsed)
	}
	if !s.isRunning() {
		t.Fatal("start 返回后进程必须仍在运行（尚未就绪，之后自行完成启动）")
	}
	// 此刻 clash api 应尚未就绪（3 秒延迟未到），证明返回的是「启动中」而非真就绪
	if conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("此刻 clash api 不应已就绪（延迟监听未到，弱网下载仍在进行）")
	}
	// 延迟到点后应自行完成就绪，无需任何外部干预
	if !waitFor(func() bool {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		return false
	}, 8*time.Second) {
		t.Fatal("延迟到点后 clash api 应自行就绪（弱网下载完成，内核最终启动成功）")
	}
	cmd := s.cmd
	defer killAndWait(cmd)
}

// 验证 issue #21②：clash api 端口被其它程序占用时，start 应在拉起前预检失败并给出明确错误，
// 而非就绪拨号拨到占用者身上误报成功（sing-box 要到启动最后阶段才发现冲突退出）
func TestSingboxStartFailsWhenClashAPIPortOccupied(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	// 先占住一个随机端口，模拟其它程序已监听 clash api 地址
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("占用端口: %v", err)
	}
	defer ln.Close()

	dir := t.TempDir()
	config := &Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, withClashAPI(ln.Addr().String())),
		dir:     dir,
	}
	s, err := newSingbox(config)
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	err = s.start()
	if err == nil {
		t.Fatal("clash api 端口被占时 start() 应预检失败（此前拨号拨到占用者身上误报成功）")
	}
	if !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("错误应指明端口被占用: %v", err)
	}
	if s.isRunning() {
		t.Fatal("端口被占时不应拉起子进程")
	}
}

// 验证 issue #17①③：运行中崩溃后 watcher 如实清空状态（/status 不再谎报 running）
func TestSingboxStatusReflectsUnexpectedExit(t *testing.T) {
	s := newFakeSingbox(t)
	cmd := s.cmd
	defer killAndWait(cmd) // 断言失败时兜底回收

	// 模拟内核运行中崩溃
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill: %v", err)
	}
	if !waitFor(func() bool { return !s.isRunning() }, 5*time.Second) {
		t.Fatal("内核崩溃后状态应变为 stopped（watcher 清空 s.cmd）")
	}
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

// 验证 issue #22：拉起 sing-box 须带 --disable-color，
// 否则内核写管道的日志带 ANSI 颜色码，随错误透出时 App 端显示乱码控制字符
func TestNewSingboxCMDIncludesDisableColor(t *testing.T) {
	cmd := newSingboxCMD(&Config{Config: `C:\fake\config.json`, dir: `C:\fake`})
	found := false
	for _, arg := range cmd.Args {
		if arg == "--disable-color" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("sing-box 启动参数应包含 --disable-color，实际: %v", cmd.Args)
	}
	// 首参仍是 run：TestMain 的假 sing-box 拦截依赖此约定
	if cmd.Args[1] != "run" {
		t.Fatalf("首参应保持为 run（假 sing-box 依赖），实际: %v", cmd.Args[1])
	}
	// 配置经标准输入传入，内核不再自己读配置文件
	if cmd.Args[2] != "-c" || cmd.Args[3] != "stdin" {
		t.Fatalf("应以 -c stdin 传配置，实际: %v", cmd.Args)
	}
}

// 启动前检查不通过时，start 返回错误，不拉起内核
func TestSingboxStartRejectsUncheckedConfig(t *testing.T) {
	loadSingboxConfig = loadCheckedConfig
	t.Cleanup(func() { loadSingboxConfig = os.ReadFile })

	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "using_config.json")
	body := `{"log": {"output": "box.log"}, "outbounds": [{"type": "direct", "tag": "direct"}]}`
	if err := os.WriteFile(cfgPath, []byte(body), 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	s, err := newSingbox(&Config{Execute: exe, Config: cfgPath, dir: dir})
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })

	if err := s.start(); err == nil || !strings.Contains(err.Error(), "log.output") {
		t.Fatalf("应因 log.output 拒绝启动，实际: %v", err)
	}
	if s.isRunning() {
		t.Fatal("检查不通过时不应拉起内核")
	}
}

// 内核从标准输入收到的是加载器返回的内容，不是磁盘上的配置：磁盘配置会让假内核秒退，
// 加载器返回的配置让它监听 clash api 就绪。标准输入为空时假内核既不退出也不监听，
// 所以 start 成功后该地址可拨通，才说明交给内核的是加载器返回的配置
func TestSingboxStartPassesLoadedConfigToCore(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", freeTCPPort(t))
	loaded, err := json.Marshal(withClashAPI(addr))
	if err != nil {
		t.Fatalf("marshal fake config: %v", err)
	}
	loadSingboxConfig = func(string) ([]byte, error) { return loaded, nil }
	t.Cleanup(func() { loadSingboxConfig = os.ReadFile })

	dir := t.TempDir()
	s, err := newSingbox(&Config{
		Execute: exe,
		Config:  writeFakeConfig(t, dir, fakeConfig{Die: true}),
		dir:     dir,
	})
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	// LIFO：先停内核、再关日志句柄，TempDir 才能清理
	t.Cleanup(func() { s.logger.Close() })
	if err := s.start(); err != nil {
		t.Fatalf("start 应使用加载器返回的配置并就绪，实际: %v", err)
	}
	t.Cleanup(func() { _ = s.stop() })
	if !s.isRunning() {
		t.Fatal("start 成功后内核应在运行")
	}
	if !waitFor(func() bool { return dialOK(addr) }, time.Second) {
		t.Fatalf("内核应按加载器返回的配置监听 %s", addr)
	}
}
