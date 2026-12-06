package interval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// tailWriter 保留最近约 4KB 输出，供异常退出诊断（issue #17：失败原因透出）
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
}

const tailMaxBytes = 4096

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > tailMaxBytes {
		w.buf = w.buf[len(w.buf)-tailMaxBytes:]
	}
	w.mu.Unlock()
	return len(p), nil
}

func (w *tailWriter) reset() {
	w.mu.Lock()
	w.buf = nil
	w.mu.Unlock()
}

func (w *tailWriter) snapshot() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

// ansiColorRegex 匹配终端 SGR 颜色转义序列（如 ESC[31m / ESC[0m）。
// sing-box 日志默认带颜色码，即使输出到管道也不例外（issue #22）
var ansiColorRegex = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// summarizeTail 把 tailWriter 留存的子进程原始输出压成给用户看的一行错误摘要（issue #22）：
// 先剥掉 ANSI 颜色码，再取最后一条 FATAL 行（无则最后一条 ERROR 行）；两者皆无时回退为
// 剥码后的完整输出。完整原始输出由 watch() 记入 .helper.log 与 .helper-sing-box.log，不在此丢弃。
// 级别匹配用行首前缀而非精确格式，兼容真实内核的 "FATAL[0000] " 与假内核的 "FATAL: " 两种写法
func summarizeTail(output string) string {
	clean := ansiColorRegex.ReplaceAllString(output, "")
	var lastFatal, lastError string
	for _, line := range strings.Split(clean, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "FATAL"):
			lastFatal = line
		case strings.HasPrefix(line, "ERROR"):
			lastError = line
		}
	}
	if lastFatal != "" {
		return lastFatal
	}
	if lastError != "" {
		return lastError
	}
	return strings.TrimSpace(clean)
}

type singbox struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	config *Config
	// logger 持有 .helper-sing-box.log 的 O_APPEND 句柄；logW 是它的封顶包装，
	// 子进程输出实际写入路径（见 start 的 MultiWriter）
	logger *os.File
	logW   *CappedWriter
	tail   *tailWriter
	exited chan struct{}
	waitErr error
}

func newSingbox(config *Config) (*singbox, error) {
	logger, err := os.OpenFile(
		filepath.Join(config.dir, ".helper-sing-box.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND,
		0644,
	)
	if err != nil {
		return nil, err
	}
	s := &singbox{
		config: config,
		logger: logger,
		logW:   NewCappedWriter(logger),
		tail:   &tailWriter{},
	}
	return s, nil
}

// readyWaitTimeout 启动结果观察窗口（issue #21 语义修正：不再是「拨号超时」）：
// 窗口内进程退出 → 失败；clash api 可拨通 → 提前成功；窗口结束仍存活 → 同样成功（启动中）。
// sing-box 的 clash api 在启动最后阶段才监听（前置同步下载面板/规则集，弱网下远超窗口），
// 「起不来」的常见形态（配置错误/端口冲突/TUN 失败）都会表现为进程自行退出，由 watcher 捕获，
// 因此等待窗口只需覆盖「秒退类失败的曝光时间」。包级变量便于测试缩短
var readyWaitTimeout = 2 * time.Second

// stopSingboxProcess 指向平台实现 stopSingboxCMD 的包级变量，测试可替换以模拟各停止路径
var stopSingboxProcess = stopSingboxCMD

// watch 独占 cmd.Wait()（issue #17①：此前启动后无人 Wait，内核退出后状态一直谎报 running）：
// 进程退出后如实清空运行状态并 close(exited) 通知就绪等待与停止路径，同时记录退出原因与输出尾部
func (s *singbox) watch(cmd *exec.Cmd, exited chan struct{}) {
	err := cmd.Wait()
	s.mu.Lock()
	mine := s.cmd == cmd
	if mine {
		s.cmd = nil
		s.waitErr = err
		s.exited = nil
	}
	s.mu.Unlock()
	close(exited)
	if mine {
		log.Printf("[HELPER] sing-box exited: %v; recent output: %s", err, s.tail.snapshot())
	}
}

// exitError 组装进程退出错误（退出错误 + 输出摘要），供 start 失败原因透出给 App。
// 摘要只取最后一条 FATAL/ERROR 行并剥掉 ANSI 颜色码（issue #22：此前 4KB 原始输出
// 连同终端颜色码原样透出，App SnackBar 显示一段夹着乱码控制字符的英文日志）
func (s *singbox) exitError() error {
	s.mu.Lock()
	err := s.waitErr
	s.mu.Unlock()
	return fmt.Errorf("sing-box exited: %v; recent output: %s", err, summarizeTail(s.tail.snapshot()))
}

func (s *singbox) start() error {
	s.mu.Lock()
	if s.cmd != nil {
		s.mu.Unlock()
		return errors.New("singbox is running")
	}
	s.tail.reset()
	// 启动前检查配置，检查通过的内容经标准输入交给内核（见 configcheck.go）。
	// 端口预检与就绪探测都用这份内容里的 clash api 地址，不再另读配置文件，
	// 三者针对的才是内核实际要监听的地址
	body, err := loadSingboxConfig(s.config.Config)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	apiAddr, hasAPI := clashAPIAddr(body)
	// clash api 端口预检（issue #21②）：端口被其它程序占用时，就绪拨号会拨到占用者身上误报成功，
	// 而 sing-box 要到启动最后阶段才发现冲突退出；拉起前试监听可立即给出明确错误
	if hasAPI {
		if err := preflightClashAPIPort(apiAddr); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	cmd := newSingboxCMD(s.config)
	// MultiReader 读完后丢掉对内部 reader 的引用，配置内容不随 s.cmd 留到内核退出
	cmd.Stdin = io.MultiReader(bytes.NewReader(body))
	// 子进程 stdout/stderr 经封顶包装写入日志文件（超 10MB 重建保留最近 2MB），
	// 同时留痕内存尾部供失败摘要；exec 因 MultiWriter 非 *os.File 会建管道经本进程转发，
	// 全部字节都过这里的 Go 代码，封顶因此可精确生效
	cmd.Stdout = io.MultiWriter(s.logW, s.tail)
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		s.mu.Unlock()
		return err
	}
	// 平台钩子：把子进程生命周期绑定到 helper 进程（Windows 上是 Job Object，见 s_windows.go）。
	// 绑定失败只告警不中断：代理仍可用，极端残留场景由服务启动时的清理兜底
	if err := postSingboxStart(cmd); err != nil {
		log.Println("[HELPER WARNING] post singbox start:", err)
	}
	exited := make(chan struct{})
	s.cmd = cmd
	s.exited = exited
	s.mu.Unlock()
	go s.watch(cmd, exited)

	// 就绪门禁（issue #17② + #21 修正）：start 返回失败 = 等待期间进程退出（带真实原因）。
	// 窗口结束仍存活按「启动中」成功返回——弱网首连时面板/规则集下载会把 clash api listen
	// 推迟到远超窗口，此时进程是健康的，杀掉会导致重连死循环；后续若真的退出由插件存活轮询兜底
	if err := s.waitReady(exited, apiAddr, hasAPI); err != nil {
		_ = s.stop() // 此路径下进程已退、watcher 已清空状态，stop 为 no-op 防御
		return err
	}
	return nil
}

func (s *singbox) stop() error {
	s.mu.Lock()
	cmd := s.cmd
	exited := s.exited
	s.mu.Unlock()
	if cmd == nil || exited == nil {
		return nil
	}
	if err := stopSingboxProcess(cmd, exited); err != nil {
		// issue #18③：停止失败保留运行状态并上报错误，不谎报已停止。
		// Wait/收尸由运行期 watcher 独占负责（issue #17①/#18②）；
		// 兜底：helper 进程退出时 Job Object 会结束残留内核（#19）
		log.Println("[HELPER WARNING] singbox stop failed:", err)
		return err
	}
	return nil // watcher 已确认退出并清空状态
}

func (s *singbox) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cmd != nil
}

func (s *singbox) restart() error {
	if s.isRunning() {
		if err := s.stop(); err != nil {
			// 旧进程未确认退出，不能抢跑新进程去抢 TUN/端口（issue #18）
			log.Println("[HELPER WARNING] singbox restart stop failed:", err)
			return err
		}
	}
	return s.start()
}

// waitReady 等 sing-box 启动结果（issue #17② + #21 修正）：
// 唯一失败条件是「等待期间进程退出」——配置错误、入站端口被占、TUN 失败等 sing-box 均会自行退出，
// 由 watcher 经 exited 通知并透出最近输出；配置启用 clash api → 拨号可通则提前返回成功，
// 窗口结束仍存活同样返回成功（弱网首连时下载阻塞 listen，进程仍在启动中，见 readyWaitTimeout 注释）；
// 未启用 → 存活一个窗口即视为就绪。addr / hasAPI 来自 start 加载的配置内容（见 clashAPIAddr）
func (s *singbox) waitReady(exited <-chan struct{}, addr string, hasAPI bool) error {
	deadline := time.Now().Add(readyWaitTimeout)
	for {
		select {
		case <-exited:
			return s.exitError()
		default:
		}
		if !hasAPI {
			// 原生配置可能没有 clash api：无可探测端点，存活一个窗口即认为就绪
			time.Sleep(readyWaitTimeout)
			select {
			case <-exited:
				return s.exitError()
			default:
			}
			return nil
		}
		if conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond); err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			// 窗口结束仍存活：按「启动中」成功返回，不得终止进程（issue #21①：
			// 旧实现在此判失败并杀掉健康进程，弱网首连陷入重连死循环）
			log.Printf("[HELPER] clash api (%s) 暂不可达但 sing-box 仍在运行，按启动中返回成功", addr)
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// preflightClashAPIPort 在拉起 sing-box 前预检 clash api 端口（issue #21②）：
// 试监听失败说明地址已被其它程序占用——此时就绪门禁的拨号会拨到占用者身上误报成功，
// 且 sing-box 要到启动最后阶段才发现冲突退出（中间可能还隔着面板下载）。试监听成功即释放
// （listen socket 关闭后端口立即可再绑定）；与 sing-box 随后的绑定之间存在微小竞态，属尽力而为的
// 预检，最终一致性由 sing-box 绑定失败退出 + watcher + 插件存活轮询保证
func preflightClashAPIPort(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("clash api address %s is already in use: %w", addr, err)
	}
	_ = ln.Close()
	return nil
}

// clashAPIAddr 从 sing-box 配置内容解析 clash api 监听地址（external_controller）；
// 内容无法解析或无该字段时 ok=false
func clashAPIAddr(body []byte) (string, bool) {
	var cfg struct {
		Experimental *struct {
			ClashAPI *struct {
				ExternalController string `json:"external_controller"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		return "", false
	}
	if cfg.Experimental == nil || cfg.Experimental.ClashAPI == nil ||
		cfg.Experimental.ClashAPI.ExternalController == "" {
		return "", false
	}
	addr := cfg.Experimental.ClashAPI.ExternalController
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	return addr, true
}
