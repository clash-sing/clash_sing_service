package interval

import (
	"testing"
	"time"
)

// fakeStopper：可控的 service.Service 替身，仅实现 Stop。
type fakeStopper struct {
	block chan struct{} // 非 nil 时 Stop 阻塞直到该 channel 关闭
	err   error         // Stop 的返回值（阻塞模式下关闭后返回）
}

func (f *fakeStopper) Stop() error {
	if f.block != nil {
		<-f.block
	}
	return f.err
}

func TestStopWithTimeout(t *testing.T) {
	t.Run("Stop 及时完成返回其结果", func(t *testing.T) {
		s := &fakeStopper{}
		if err := StopWithTimeout(s, time.Second); err != nil {
			t.Fatalf("期望 nil, 实际: %v", err)
		}
	})

	t.Run("Stop 返回错误时透传", func(t *testing.T) {
		s := &fakeStopper{err: errFake}
		err := StopWithTimeout(s, time.Second)
		if err != errFake {
			t.Fatalf("期望透传 errFake, 实际: %v", err)
		}
	})

	t.Run("Stop 卡住超过超时返回超时错误", func(t *testing.T) {
		s := &fakeStopper{block: make(chan struct{})}
		defer close(s.block) // 测试结束后放行 goroutine，避免泄漏
		start := time.Now()
		err := StopWithTimeout(s, 50*time.Millisecond)
		if err == nil {
			t.Fatal("期望超时错误, 实际 nil")
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("超时控制失效, 耗时 %v", elapsed)
		}
	})
}

// errFake：独立的哨兵错误，避免与真实错误类型耦合。
var errFake = &fakeError{"fake stop error"}

type fakeError struct{ msg string }

func (e *fakeError) Error() string { return e.msg }
