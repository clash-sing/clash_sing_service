package main

import (
	"clash_sing_service/interval"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kardianos/service"
)

var (
	infoCmd      *flag.FlagSet
	versionCmd   *flag.FlagSet
	statusCmd    *flag.FlagSet
	installCmd   *flag.FlagSet
	uninstallCmd *flag.FlagSet
	startCmd     *flag.FlagSet
	stopCmd      *flag.FlagSet
	restartCmd   *flag.FlagSet
	serviceCmd   *flag.FlagSet
	serviceDir   *string
)

func init() {
	infoCmd = flag.NewFlagSet("info", flag.ExitOnError)
	versionCmd = flag.NewFlagSet("version", flag.ExitOnError)
	statusCmd = flag.NewFlagSet("status", flag.ExitOnError)
	installCmd = flag.NewFlagSet("install", flag.ExitOnError)
	uninstallCmd = flag.NewFlagSet("uninstall", flag.ExitOnError)
	startCmd = flag.NewFlagSet("start", flag.ExitOnError)
	stopCmd = flag.NewFlagSet("stop", flag.ExitOnError)
	restartCmd = flag.NewFlagSet("restart", flag.ExitOnError)
	serviceCmd = flag.NewFlagSet("service", flag.ExitOnError)
	serviceDir = serviceCmd.String("dir", "", "服务模式使用的配置目录（用户存储根）")
}

func getStdLogger() (*os.File, error) {
	return os.Stdout, nil
}

// getFileLogger 打开 .helper.log 并返回两个视图：裸句柄 f（供 os.Stdout/os.Stderr
// 重定向——类型必须是 *os.File）与封顶包装 w（供 log.SetOutput——log 包是大头写入路径）。
// 构造封顶包装时会顺带重建存量超限文件（如历史遗留的几十 MB 旧日志）
func getFileLogger(config *interval.Config) (*os.File, io.Writer, error) {
	f, err := os.OpenFile(
		filepath.Join(config.GetDir(), ".helper.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND,
		0644,
	)
	if err != nil {
		return nil, nil, err
	}
	return f, interval.NewCappedWriter(f), nil
}

func main() {
	var cmd string
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "info":
		fmt.Println(info())
	case "version":
		parts := strings.Split(interval.Version, ".")
		var result strings.Builder
		result.WriteString("1")
		for _, p := range parts {
			num, _ := strconv.Atoi(p)
			result.WriteString(fmt.Sprintf("%02d", num))
		}
		fmt.Println(result.String())
	case "status":
		fmt.Println(status())
	case "install":
		if err := installCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if err := install(); err != nil {
			panic(err)
		}
	case "uninstall":
		if err := uninstallCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if err := uninstall(); err != nil {
			panic(err)
		}
	case "start":
		if err := startCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if err := start(); err != nil {
			panic(err)
		}
	case "restart":
		if err := restartCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if err := restart(); err != nil {
			panic(err)
		}
	case "stop":
		if err := stopCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if err := stop(); err != nil {
			panic(err)
		}
	case "service":
		if err := serviceCmd.Parse(os.Args[2:]); err != nil {
			panic(err)
		}
		if *serviceDir == "" {
			panic("service 子命令缺少 -dir")
		}
		if err := interval.SetConfigDirOverride(*serviceDir); err != nil {
			panic(err)
		}
		if err := run(true); err != nil {
			panic(err)
		}
	case "cleanup":
		if err := interval.CleanupProgramData(); err != nil {
			panic(err)
		}
	default:
		if cmd != "" {
			// 未知子命令一律拒绝：空参是 SCM 启动服务本体的唯一合法入口。
			// 若误入 run()，旧版二进制收到新子命令（如 restart）会以服务本体
			// 身份在提权上下文流浪——清理孤儿 sing-box、改写 helper.json 端口、
			// 永久挂起，把升级误打包放大为服务劫持。
			fmt.Fprintf(os.Stderr, "未知子命令: %s\n", cmd)
			os.Exit(1)
		}
		if err := run(false); err != nil {
			panic(err)
		}
	}
}

func mustReadConfig() *interval.Config {
	config, err := interval.ReadConfig()
	if err != nil {
		panic(err)
	}
	return config
}

func info() string {
	config := mustReadConfig()
	return strings.Join([]string{
		fmt.Sprintf("Version: %v", interval.Version),
		fmt.Sprintf("Execute: %v", config.Execute),
		fmt.Sprintf("Config: %v", config.Config),
		fmt.Sprintf("HelperName: %v", config.HelperName),
		fmt.Sprintf("HelperDisplayName: %v", config.HelperDisplayName),
		fmt.Sprintf("HelperDescription: %v", config.HelperDescription),
		fmt.Sprintf("Port: %d", config.Port),
	}, "\n")
}

func status() string {
	srv, err := newService(mustReadConfig(), nil, nil)
	if err != nil {
		return "error"
	}
	if interval.IsRunningByAPI() {
		return "running"
	}
	status, err := srv.Status()
	if err != nil {
		if err == service.ErrNotInstalled {
			return "notInstalled"
		}
		if interval.IsAccessDeniedError(err) {
			return "stopped"
		}
		return "error"
	}
	switch status {
	case service.StatusUnknown:
		return "unknown"
	case service.StatusRunning:
		return "running"
	case service.StatusStopped:
		return "stopped"
	default:
		return "unknown"
	}
}

func install() error {
	config := mustReadConfig()
	logger, logOut, err := getFileLogger(config)
	if err != nil {
		return err
	}
	srv, err := newService(mustReadConfig(), logger, logOut)
	if err != nil {
		return err
	}
	srv.Uninstall()
	if err := srv.Install(); err != nil {
		log.Println("Helper install failed:", err)
		return err
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper install do start failed:", err)
	}
	log.Println("Helper install finish")
	return nil
}

func uninstall() error {
	config := mustReadConfig()
	logger, logOut, err := getFileLogger(config)
	if err != nil {
		return err
	}
	srv, err := newService(mustReadConfig(), logger, logOut)
	if err != nil {
		return err
	}
	if err := srv.Stop(); err != nil {
		log.Println("Helper uninstall do stop failed:", err)
	}
	if err := srv.Uninstall(); err != nil {
		log.Println("Helper uninstall failed:", err)
		return err
	}
	log.Println("Helper uninstall finish")
	return nil
}

func start() error {
	config := mustReadConfig()
	logger, logOut, err := getFileLogger(config)
	if err != nil {
		return err
	}
	srv, err := newService(mustReadConfig(), logger, logOut)
	if err != nil {
		return err
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper start failed:", err)
		return err
	}
	log.Println("Helper start finish")
	return nil
}

// restart 幂等重启系统服务：服务 running 时先经 SCM 同步停止（阻塞等待真正
// stopped），随后启动——供 App 侧在 helper 更新落盘后使新版无感生效。
// 提权子命令（与 install/uninstall/start 同级权限要求）。服务当前非 running
// （stopped 等）时跳过停止直接启动；任一步失败返回错误。
func restart() error {
	config := mustReadConfig()
	logger, logOut, err := getFileLogger(config)
	if err != nil {
		return err
	}
	srv, err := newService(mustReadConfig(), logger, logOut)
	if err != nil {
		return err
	}
	if status, err := srv.Status(); err == nil && status == service.StatusRunning {
		// 外层超时规避 kardianos stopWait 的上游缺陷（服务卡 StopPending 时
		// 无限轮询，提权进程挂死累积），见 interval.StopWithTimeout 注释
		if err := interval.StopWithTimeout(srv, 30*time.Second); err != nil {
			log.Println("Helper restart do stop failed:", err)
			return err
		}
	} else if err != nil {
		// 提权上下文下 SCM 查询不应失败；仅记日志，交由随后的 Start 如实报错
		log.Println("Helper restart query status failed:", err)
	}
	if err := srv.Start(); err != nil {
		log.Println("Helper restart do start failed:", err)
		return err
	}
	log.Println("Helper restart finish")
	return nil
}

func stop() error {
	if status() == "running" {
		if err := interval.ShutdownByAPI(); err != nil {
			log.Println("Helper stop failed:", err)
			return err
		}
		log.Println("Helper stop finish")
	} else {
		log.Println("Helper not running")
	}
	return nil
}

func run(serviceMode bool) error {
	config := mustReadConfig()
	if serviceMode {
		trusted, err := interval.TrustedSingBoxPath()
		if err != nil {
			return err
		}
		config.Execute = trusted
	}
	logger, logOut, err := getFileLogger(config)
	if err != nil {
		return err
	}
	srv, err := newService(config, logger, logOut)
	if err != nil {
		return err
	}
	if err := srv.Run(); err != nil {
		log.Println("Helper run failed:", err)
		return err
	}
	log.Println("Helper run finish")
	return nil
}
