//go:build windows

package interval

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kardianos/service"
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

func TestValidateServiceNameRejectsUnsafe(t *testing.T) {
	for _, name := range []string{"", "a b", "a;b", "a\\b", strings.Repeat("a", 65)} {
		if err := ValidateServiceName(name); err == nil {
			t.Fatalf("%q 应被拒绝", name)
		}
	}
	if err := ValidateServiceName("clash_sing_service"); err != nil {
		t.Fatal(err)
	}
}

// fakeService 记录调用顺序，供安装/卸载编排测试。
type fakeService struct {
	calls        []string
	status       service.Status
	statusErr    error
	installErr   bool
	installFail  bool
	uninstallErr error
}

func (f *fakeService) Start() error   { f.calls = append(f.calls, "start"); return nil }
func (f *fakeService) Stop() error    { f.calls = append(f.calls, "stop"); return nil }
func (f *fakeService) Restart() error { f.calls = append(f.calls, "restart"); return nil }
func (f *fakeService) Status() (service.Status, error) {
	if f.statusErr != nil {
		return 0, f.statusErr
	}
	return f.status, nil
}
func (f *fakeService) Logger(chan<- error) (service.Logger, error)       { return nil, nil }
func (f *fakeService) SystemLogger(chan<- error) (service.Logger, error) { return nil, nil }
func (f *fakeService) String() string                              { return "fake" }
func (f *fakeService) Platform() string                            { return "fake" }
func (f *fakeService) Run() error                                  { return nil }
func (f *fakeService) Install() error {
	f.calls = append(f.calls, "install")
	if f.installFail {
		return errors.New("install failed")
	}
	if f.installErr {
		f.installErr = false
		return errors.New("marked for deletion")
	}
	return nil
}
func (f *fakeService) Uninstall() error {
	f.calls = append(f.calls, "uninstall")
	return f.uninstallErr
}

func TestInstallServiceOrderAndManifest(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeThreeFakeBinaries(t, src)
	cfg := &Config{
		Execute: filepath.Join(src, singBoxExeName), Config: filepath.Join(src, "using_config.json"),
		dir: src, HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	oldPrepare, oldValidate, oldDelay := prepareDeployDir, validateTarget, installRetryDelay
	prepareDeployDir = func() (string, error) { return dst, nil }
	validateTarget = func(service.Service, *Config) error { return nil }
	installRetryDelay = 0
	t.Cleanup(func() {
		prepareDeployDir, validateTarget, installRetryDelay = oldPrepare, oldValidate, oldDelay
	})

	oldSvc := &fakeService{status: service.StatusRunning}
	newSvc := &fakeService{status: service.StatusStopped, installErr: true}
	if err := InstallService(cfg, oldSvc, func() (service.Service, error) { return newSvc, nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(oldSvc.calls, []string{"stop", "uninstall"}) {
		t.Fatalf("old calls = %#v", oldSvc.calls)
	}
	if !reflect.DeepEqual(newSvc.calls, []string{"install", "install", "start"}) {
		t.Fatalf("new calls = %#v（应有一次 marked-for-deletion 重试）", newSvc.calls)
	}
	if _, err := os.Stat(filepath.Join(dst, deploymentManifestName)); err != nil {
		t.Fatalf("Install 成功后应写清单: %v", err)
	}
	if cfg.Execute != filepath.Join(dst, singBoxExeName) {
		t.Fatalf("Execute = %q, want ProgramData sing-box（存量迁移）", cfg.Execute)
	}
}

func TestInstallServiceFallsBackWhenDeployFails(t *testing.T) {
	src := t.TempDir()
	writeThreeFakeBinaries(t, src)
	cfg := &Config{
		Execute: filepath.Join(src, singBoxExeName), Config: filepath.Join(src, "using_config.json"),
		dir: src, HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	oldPrepare, oldValidate, oldDelay := prepareDeployDir, validateTarget, installRetryDelay
	prepareDeployDir = func() (string, error) { return "", errors.New("denied") }
	validateTarget = func(service.Service, *Config) error { return nil }
	installRetryDelay = 0
	t.Cleanup(func() {
		prepareDeployDir, validateTarget, installRetryDelay = oldPrepare, oldValidate, oldDelay
	})

	newSvc := &fakeService{}
	if err := InstallService(cfg, &fakeService{}, func() (service.Service, error) { return newSvc, nil }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(newSvc.calls, []string{"install", "start"}) {
		t.Fatalf("fallback calls = %#v", newSvc.calls)
	}
	if _, err := os.Stat(filepath.Join(src, deploymentManifestName)); !os.IsNotExist(err) {
		t.Fatal("部署失败不应写清单")
	}
}

func TestUninstallServiceStopsAndCleansProgramData(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	bin := filepath.Join(root, "ClashSing", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	known := []string{helperExeName, singBoxExeName, libcronetDLLName, deploymentManifestName}
	for _, name := range known {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("x"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	oldOwner, oldValidate := pathOwnerAllowed, validateTarget
	pathOwnerAllowed = func(string) (bool, error) { return true, nil }
	validateTarget = func(service.Service, *Config) error { return nil }
	t.Cleanup(func() { pathOwnerAllowed, validateTarget = oldOwner, oldValidate })

	cfg := &Config{
		HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
		Execute: filepath.Join(bin, singBoxExeName), dir: t.TempDir(),
	}
	svc := &fakeService{status: service.StatusRunning}
	if err := UninstallService(cfg, svc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(svc.calls, []string{"stop", "uninstall"}) {
		t.Fatalf("calls = %#v", svc.calls)
	}
	for _, name := range known {
		if _, err := os.Stat(filepath.Join(bin, name)); !os.IsNotExist(err) {
			t.Fatalf("%s 应被清理", name)
		}
	}
}

// TestInstallServiceFallsBackWhenInstallFailsAfterDeploy 校验部署成功后 Install
// 失败时回滚 execute 并用暂存目录恢复旧布局，避免机器上完全没有服务。
func TestInstallServiceFallsBackWhenInstallFailsAfterDeploy(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeThreeFakeBinaries(t, src)
	cfg := &Config{
		Execute: filepath.Join(src, singBoxExeName), Config: filepath.Join(src, "using_config.json"),
		dir: src, HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	oldPrepare, oldValidate, oldDelay := prepareDeployDir, validateTarget, installRetryDelay
	prepareDeployDir = func() (string, error) { return dst, nil }
	validateTarget = func(service.Service, *Config) error { return nil }
	installRetryDelay = 0
	t.Cleanup(func() {
		prepareDeployDir, validateTarget, installRetryDelay = oldPrepare, oldValidate, oldDelay
	})

	deployed := &fakeService{installFail: true}
	legacy := &fakeService{}
	var factoryCalls int
	factory := func() (service.Service, error) {
		factoryCalls++
		if factoryCalls == 1 {
			return deployed, nil
		}
		return legacy, nil
	}
	if err := InstallService(cfg, &fakeService{}, factory); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(legacy.calls, []string{"install", "start"}) {
		t.Fatalf("legacy calls = %#v", legacy.calls)
	}
	if cfg.Execute != filepath.Join(src, singBoxExeName) {
		t.Fatalf("Execute = %q, want staging sing-box（回滚）", cfg.Execute)
	}
	if _, err := os.Stat(filepath.Join(dst, deploymentManifestName)); !os.IsNotExist(err) {
		t.Fatal("回退旧布局不应写清单")
	}
}

// TestUninstallServiceCleansWhenServiceAbsent 校验服务不存在时跳过 Uninstall，
// 仍执行 ProgramData 清理（kardianos 的 Uninstall 对不存在服务返回普通错误）。
func TestUninstallServiceCleansWhenServiceAbsent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramData", root)
	bin := filepath.Join(root, "ClashSing", "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	known := filepath.Join(bin, singBoxExeName)
	if err := os.WriteFile(known, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	oldOwner, oldValidate := pathOwnerAllowed, validateTarget
	pathOwnerAllowed = func(string) (bool, error) { return true, nil }
	validateTarget = func(service.Service, *Config) error { return nil }
	t.Cleanup(func() { pathOwnerAllowed, validateTarget = oldOwner, oldValidate })

	cfg := &Config{
		HelperName: "clash_sing_service", HelperDisplayName: "d", HelperDescription: "d",
		Execute: filepath.Join(bin, singBoxExeName), dir: t.TempDir(),
	}
	svc := &fakeService{
		statusErr:    service.ErrNotInstalled,
		uninstallErr: errors.New("service clash_sing_service is not installed"),
	}
	if err := UninstallService(cfg, svc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(svc.calls, ","), "uninstall") {
		t.Fatalf("服务不存在时不应调用 Uninstall: %#v", svc.calls)
	}
	if _, err := os.Stat(known); !os.IsNotExist(err) {
		t.Fatal("ProgramData 清理未执行")
	}
}

// TestIsKnownHelperImagePath 校验只接受本产品的 helper ImagePath（含其他用户 profile）。
func TestIsKnownHelperImagePath(t *testing.T) {
	yes := []string{
		`C:\Users\alice\AppData\Local\com.clashsing\clash_sing_app\clash_sing_helper.exe`,
		`"C:\Users\bob\AppData\Local\com.clashsing\clash_sing_app\clash_sing_helper.exe" service -dir x`,
		`C:\ProgramData\ClashSing\bin\clash_sing_helper.exe`,
	}
	no := []string{
		`C:\Windows\System32\svchost.exe`,
		`C:\Users\alice\AppData\Local\Other\clash_sing_helper.exe`,
		"",
	}
	for _, p := range yes {
		if !isKnownHelperImagePath(p) {
			t.Fatalf("%q 应被接受", p)
		}
	}
	for _, p := range no {
		if isKnownHelperImagePath(p) {
			t.Fatalf("%q 应被拒绝", p)
		}
	}
}
