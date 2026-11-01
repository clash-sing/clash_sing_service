package main

import (
	"clash_sing_service/interval"
	"io"
	"log"
	"os"
	"path/filepath"

	"github.com/kardianos/service"
)

type Program struct {
	config *interval.Config
	api    *interval.API
}

func (p *Program) Start(srv service.Service) error {
	// 服务（含崩溃后自动重启）启动时，先清理上次可能残留的 sing-box 进程（issue #19 兜底防御）
	if err := interval.CleanupOrphanSingbox(p.config.Execute); err != nil {
		log.Println("[HELPER WARNING] cleanup orphan singbox:", err)
	}
	// 清理遗留 .old 副本（App 更新时重命名降级的产物）。
	// 此处覆盖所有服务启动路径（restart/start/install/开机自启/故障拉起），
	// 且旧服务进程此时必已退出、文件已解锁，正常路径下删除必成功。
	// 除 helper 自身外，还清理 sing-box 及其依赖 libcronet 的 .old——
	// 「已连接状态下重启 App」时二者被 sing-box 进程锁定同样走重命名降级
	// （Windows 对被加载的 dll 与运行中的 exe 同样允许重命名），而服务
	// 启动时 sing-box 必已退出，此处是唯一可靠的清理点（否则每次累积
	// 80MB+ 垃圾）。libcronet.dll 与 sing-box 同目录部署是 App 侧的既有约定。
	if exe, err := os.Executable(); err == nil {
		if err := interval.CleanupStaleOldFile(exe); err != nil {
			log.Println("[HELPER WARNING] cleanup stale .old:", err)
		}
	}
	if err := interval.CleanupStaleOldFile(p.config.Execute); err != nil {
		log.Println("[HELPER WARNING] cleanup stale singbox .old:", err)
	}
	if err := interval.CleanupStaleOldFile(
		filepath.Join(filepath.Dir(p.config.Execute), "libcronet.dll")); err != nil {
		log.Println("[HELPER WARNING] cleanup stale libcronet .old:", err)
	}
	p.api = interval.NewAPI(srv, p.config)
	if err := p.api.Start(); err != nil {
		return err
	}
	if err := interval.SaveConfig(p.config); err != nil {
		return err
	}
	return nil
}
func (p *Program) Stop(srv service.Service) error {
	if p.api != nil {
		if err := p.api.Stop(); err != nil {
			return err
		}
	}
	return nil
}

// initLogger 把服务进程的 stdout/stderr/log 输出重定向到 .helper.log：
// stdout/stderr 只能绑裸句柄（类型是 *os.File），log 包走封顶包装（写入大头），
// 两条路径合起来保证文件不超过 10 MB（裸句柄路径量小，由下次打开时的存量重建兜底）
func (p *Program) initLogger(f *os.File, logOut io.Writer) error {
	if f != nil {
		os.Stderr = f
		os.Stdout = f
		if logOut != nil {
			log.SetOutput(logOut)
		} else {
			log.SetOutput(f)
		}
	}
	return nil
}

func newService(config *interval.Config, f *os.File, logOut io.Writer) (service.Service, error) {
	prg := &Program{
		config: config,
	}
	if err := prg.initLogger(f, logOut); err != nil {
		return nil, err
	}
	cfg := interval.BuildServiceConfig(*config)
	srv, err := service.New(prg, cfg)
	if err != nil {
		return nil, err
	}
	return srv, nil
}
