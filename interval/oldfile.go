package interval

import "os"

// CleanupStaleOldFile 删除 helper 自身二进制的历史遗留 .old 副本。
//
// .old 是 App 侧更新 helper 时的重命名降级产物：旧文件被改名为 *.old 保留、
// 运行中的服务进程仍挂在其上，服务重启后即解锁可删。exePath 传 helper 可执行
// 文件完整路径（不含 .old 后缀，函数内部拼接）。文件不存在视为成功（返回
// nil）；删除失败返回错误，供调用方记日志，不要求调用方中断流程。
func CleanupStaleOldFile(exePath string) error {
	err := os.Remove(exePath + ".old")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
