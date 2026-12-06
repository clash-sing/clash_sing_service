package interval

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clash api 地址从交给内核的配置内容里解析，不再另读配置文件。
// 经 any 取函数值：解析入口不接收配置内容时，这里如实报告，而不是编译失败
func TestClashAPIAddrParsesBody(t *testing.T) {
	parse, ok := any(clashAPIAddr).(func([]byte) (string, bool))
	if !ok {
		t.Fatalf("clashAPIAddr 应从配置内容解析地址，实际类型 %T", clashAPIAddr)
	}
	cases := []struct {
		name   string
		body   string
		want   string
		wantOK bool
	}{
		{"完整地址", `{"experimental":{"clash_api":{"external_controller":"127.0.0.1:9090"}}}`, "127.0.0.1:9090", true},
		{"只有端口时补回环地址", `{"experimental":{"clash_api":{"external_controller":":9090"}}}`, "127.0.0.1:9090", true},
		{"空字符串", `{"experimental":{"clash_api":{"external_controller":""}}}`, "", false},
		{"没有 clash_api", `{"experimental":{"cache_file":{"enabled":true}}}`, "", false},
		{"没有 experimental", `{"outbounds":[{"type":"direct","tag":"direct"}]}`, "", false},
		{"不是 JSON", `not json`, "", false},
		{"空内容", ``, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, gotOK := parse([]byte(c.body))
			if got != c.want || gotOK != c.wantOK {
				t.Fatalf("clashAPIAddr(%q) = (%q, %v)，期望 (%q, %v)", c.body, got, gotOK, c.want, c.wantOK)
			}
		})
	}
}

// startWithStubLoader 用桩替换配置加载器后调用 start：配置文件与内核程序都不存在，
// 所以 start 用到的配置只能来自加载器。返回加载器被调用的次数与 start 的错误
func startWithStubLoader(t *testing.T, load func(string) ([]byte, error)) (*singbox, int, error) {
	t.Helper()
	orig := loadSingboxConfig
	t.Cleanup(func() { loadSingboxConfig = orig })
	calls := 0
	loadSingboxConfig = func(path string) ([]byte, error) {
		calls++
		return load(path)
	}
	dir := t.TempDir()
	s, err := newSingbox(&Config{
		Execute: filepath.Join(dir, "missing-sing-box"),
		Config:  filepath.Join(dir, "missing-config.json"),
		dir:     dir,
	})
	if err != nil {
		t.Fatalf("newSingbox: %v", err)
	}
	t.Cleanup(func() { s.logger.Close() })
	startErr := s.start()
	return s, calls, startErr
}

// assertUnlocked 断言 start 返回后锁已释放、内核未在运行
func assertUnlocked(t *testing.T, s *singbox) {
	t.Helper()
	done := make(chan bool, 1)
	go func() { done <- s.isRunning() }()
	select {
	case running := <-done:
		if running {
			t.Fatal("start 失败后不应处于运行状态")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("start 返回错误后仍持有锁")
	}
}

// occupyLoopbackPort 占用一个回环端口，测试结束释放
func occupyLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// 端口预检针对的是加载器返回的配置里的地址：配置文件不存在也能查出端口被占，
// 端口被占时不拉起内核，且整个 start 只读一次配置
func TestStartPreflightUsesLoadedConfig(t *testing.T) {
	for _, c := range []struct {
		name       string
		controller string
	}{
		{"完整地址", "127.0.0.1:%d"},
		{"只有端口", ":%d"},
	} {
		t.Run(c.name, func(t *testing.T) {
			port := occupyLoopbackPort(t)
			controller := fmt.Sprintf(c.controller, port)
			body := fmt.Sprintf(`{"experimental":{"clash_api":{"external_controller":%q}}}`, controller)
			s, calls, err := startWithStubLoader(t, func(string) ([]byte, error) {
				return []byte(body), nil
			})
			if err == nil || !strings.Contains(err.Error(), "already in use") {
				t.Fatalf("端口被占时 start 应返回 already in use 错误，实际: %v", err)
			}
			if calls != 1 {
				t.Fatalf("start 应只读一次配置，实际加载 %d 次", calls)
			}
			assertUnlocked(t, s)
		})
	}
}

// 加载的配置没有 clash api 时不做端口预检，错误来自拉起内核本身
func TestStartPreflightSkippedWithoutClashAPI(t *testing.T) {
	occupyLoopbackPort(t)
	s, calls, err := startWithStubLoader(t, func(string) ([]byte, error) {
		return []byte(`{"outbounds":[{"type":"direct","tag":"direct"}]}`), nil
	})
	if err == nil {
		t.Fatal("内核程序不存在时 start 应失败")
	}
	if strings.Contains(err.Error(), "already in use") {
		t.Fatalf("没有 clash api 时不应报端口被占，实际: %v", err)
	}
	if calls != 1 {
		t.Fatalf("start 应只读一次配置，实际加载 %d 次", calls)
	}
	assertUnlocked(t, s)
}

// 加载失败时直接返回加载器的错误：不预检，不拉起内核，锁已释放
func TestStartPreflightNotRunOnLoadFailure(t *testing.T) {
	errRejected := errors.New("sing-box config rejected: example")
	s, calls, err := startWithStubLoader(t, func(string) ([]byte, error) {
		return nil, errRejected
	})
	if !errors.Is(err, errRejected) {
		t.Fatalf("应返回加载器的错误，实际: %v", err)
	}
	if calls != 1 {
		t.Fatalf("start 应只读一次配置，实际加载 %d 次", calls)
	}
	assertUnlocked(t, s)
}
