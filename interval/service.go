package interval

import "github.com/kardianos/service"

// ServiceFactory 在资产部署完成后创建新的 service.Service（main 侧用 service.New）。
type ServiceFactory func() (service.Service, error)

// InstallService 安装/更新系统服务；平台实现负责部署与停旧服务。
func InstallService(config *Config, old service.Service, newService ServiceFactory) error {
	return installService(config, old, newService)
}

// UninstallService 卸载系统服务并清理平台特定部署文件。
func UninstallService(config *Config, srv service.Service) error {
	return uninstallService(config, srv)
}
