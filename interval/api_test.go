package interval

import (
	"net"
	"strconv"
	"testing"
	"time"
)

// 控制接口只给本机的 App 与 CLI 用（二者都连 127.0.0.1:<port>），
// 监听地址必须是回环地址，不能绑在所有网卡上。本文件不带平台标签，任意平台可跑。
func TestAPIStartListensOnLoopbackOnly(t *testing.T) {
	config := &Config{dir: t.TempDir()}
	api := NewAPI(nil, config)
	// API.Stop 不关闭 sing-box 日志句柄；Windows 不允许删除仍打开的文件，
	// 不关闭则 TempDir 清理失败。在 Start 之前注册，Start 失败时也会执行
	t.Cleanup(func() {
		if api.singbox != nil {
			api.singbox.logger.Close()
		}
	})
	if err := api.Start(); err != nil {
		t.Fatalf("API.Start: %v", err)
	}
	defer api.Stop()

	if config.Port == 0 {
		t.Fatalf("Start 之后应回写随机端口，实际端口为 0")
	}
	port := strconv.Itoa(config.Port)

	// CLI 与插件都按 127.0.0.1:<port> 连接，必须连得上
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second)
	if err != nil {
		t.Fatalf("经 127.0.0.1 连接控制接口失败: %v", err)
	}
	conn.Close()

	// 经本机已启用网卡上的非回环地址连接必须失败（没有这类地址时跳过，下一个测试不依赖网卡）
	for _, ip := range nonLoopbackIPv4s(t) {
		if conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip.String(), port), time.Second); err == nil {
			conn.Close()
			t.Fatalf("经非回环地址 %v 仍能连上控制接口", ip)
		}
	}
}

// 不依赖网卡与网络：监听器本身的地址必须是回环地址
func TestAPIListenerAddressIsLoopback(t *testing.T) {
	ln, err := (&API{}).getListener()
	if err != nil {
		t.Fatalf("getListener: %v", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !addr.IP.IsLoopback() {
		t.Fatalf("控制接口应只监听回环地址，实际监听 %v", ln.Addr())
	}
}

// nonLoopbackIPv4s 返回已启用网卡上的非回环、非链路本地 IPv4 地址
func nonLoopbackIPv4s(t *testing.T) []net.IP {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("列出本机网卡失败: %v", err)
	}
	var ips []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				ips = append(ips, ip4)
			}
		}
	}
	return ips
}
