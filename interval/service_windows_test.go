//go:build windows

package interval

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestBuildServiceConfigUsesProgramDataWhenDeployed 校验部署后服务注册使用
// ProgramData helper + `service -dir <用户目录>`。
func TestBuildServiceConfigUsesProgramDataWhenDeployed(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	bin := filepath.Join(root, "ClashSing", "bin")
	cfg := Config{
		HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
		Execute: filepath.Join(bin, singBoxExeName),
		dir:     `C:\Users\u\AppData\Local\com.clashsing\clash_sing_app`,
	}
	got := BuildServiceConfig(cfg)
	if !strings.EqualFold(got.Executable, filepath.Join(bin, helperExeName)) {
		t.Fatalf("Executable = %q", got.Executable)
	}
	wantArgs := []string{"service", "-dir", cfg.GetDir()}
	if !reflect.DeepEqual(got.Arguments, wantArgs) {
		t.Fatalf("Arguments = %#v, want %#v", got.Arguments, wantArgs)
	}
}

// TestBuildServiceConfigLegacyFromStaging 校验暂存目录安装保持旧行为
// （无 Executable/Arguments）。
func TestBuildServiceConfigLegacyFromStaging(t *testing.T) {
	cfg := Config{
		HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
		Execute: `C:\Users\u\AppData\Local\com.clashsing\clash_sing_app\sing-box.exe`,
		dir:     `C:\Users\u\AppData\Local\com.clashsing\clash_sing_app`,
	}
	got := BuildServiceConfig(cfg)
	if got.Executable != "" || len(got.Arguments) != 0 {
		t.Fatalf("legacy config 不应带 Executable/Arguments: %#v", got)
	}
}
