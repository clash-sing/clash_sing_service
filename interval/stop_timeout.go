package interval

import (
	"fmt"
	"time"
)

// serviceStopper：仅需 Stop 的最小接口，便于单测注入替身
// （kardianos 的 service.Service 天然满足本接口）。
type serviceStopper interface {
	Stop() error
}

// StopWithTimeout 为服务停止加外层超时。
//
// 背景（上游缺陷，kardianos/service v1.2.4）：Windows 实现里 Stop 走
// stopWait，其 `case <-timeout: break` 只跳出 select 不跳出外层 for——
// 服务卡在 StopPending 时 Stop 会以 50ms 间隔无限轮询，调用方（提权的
// helper.exe restart）随之挂死，累积提权僵尸进程。此处超时后返回错误，
// 让上层 restart 失败退出（main panic → 进程结束），进程退出时挂起的
// Stop goroutine 随之消亡，不泄漏。上游修复后本包装仍是无害的额外保险。
func StopWithTimeout(s serviceStopper, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() {
		done <- s.Stop()
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("等待服务停止超时（%v），服务可能卡在 StopPending", timeout)
	}
}
