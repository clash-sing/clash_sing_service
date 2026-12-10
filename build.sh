#!/usr/bin/env bash
set -e

# Config
# 版本号仅用于本地调试构建；正式发版由 CI（.github/workflows/release.yml）从 tag 名注入，勿在此维护
VERSION="0.0.0"

LDFLAGS="
-s -w
-X 'clash_sing_service/interval.Version=${VERSION}'
"

echo "Building clash_sing_helper..."
echo "Version: ${VERSION}"

echo "================================="
echo "Start build"

go mod tidy
mkdir -p .build

echo "Building darwin amd64 clash_sing_helper ..."
GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/darwin/amd64/clash_sing_helper .
echo "Build darwin amd64 clash_sing_helper success: '.build/darwin/amd64/clash_sing_helper'"

echo "Building darwin arm64 clash_sing_helper ..."
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/darwin/arm64/clash_sing_helper .
echo "Build darwin arm64 clash_sing_helper success: '.build/darwin/arm64/clash_sing_helper'"

echo "Building linux amd64 clash_sing_helper ..."
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/linux/amd64/clash_sing_helper .
echo "Build linux amd64 clash_sing_helper success: '.build/linux/amd64/clash_sing_helper'"

echo "Building linux arm64 clash_sing_helper ..."
GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/linux/arm64/clash_sing_helper .
echo "Build linux arm64 clash_sing_helper success: '.build/linux/arm64/clash_sing_helper'"

echo "Building windows 386 clash_sing_helper ..."
GOOS=windows GOARCH=386 go build -trimpath -ldflags "${LDFLAGS}" -o .build/windows/386/clash_sing_helper.exe .
echo "Build windows 386 clash_sing_helper success: '.build/windows/386/clash_sing_helper.exe'"

echo "Building windows amd64 clash_sing_helper ..."
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/windows/amd64/clash_sing_helper.exe .
echo "Build windows amd64 clash_sing_helper success: '.build/windows/amd64/clash_sing_helper.exe'"

echo "Building windows arm64 clash_sing_helper ..."
GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "${LDFLAGS}" -o .build/windows/arm64/clash_sing_helper.exe .
echo "Build windows arm64 clash_sing_helper success: '.build/windows/arm64/clash_sing_helper.exe'"

echo "================================="
echo "Start package"

mkdir -p dist

tar -C .build/darwin/amd64 -czf dist/darwin-amd64.tar.gz clash_sing_helper
echo "Package darwin amd64 clash_sing_helper success: 'dist/darwin-amd64.tar.gz'"

tar -C .build/darwin/arm64 -czf dist/darwin-arm64.tar.gz clash_sing_helper
echo "Package darwin arm64 clash_sing_helper success: 'dist/darwin-arm64.tar.gz'"

tar -C .build/linux/amd64 -czf dist/linux-amd64.tar.gz clash_sing_helper
echo "Package linux amd64 clash_sing_helper success: 'dist/linux-amd64.tar.gz'"

tar -C .build/linux/arm64 -czf dist/linux-arm64.tar.gz clash_sing_helper
echo "Package linux arm64 clash_sing_helper success: 'dist/linux-arm64.tar.gz'"

# 打包用 env -u PSModulePath 隔离：父进程若是 pwsh，会继承含 PowerShell 7 模块路径的 PSModulePath，
# Windows PowerShell 5.1 会先解析到 PS7 版 Microsoft.PowerShell.Archive（不兼容）且失败后不回退，导致 Compress-Archive 不可用
env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/386/clash_sing_helper.exe' -DestinationPath 'dist/windows-386.zip' -Force -ErrorAction Stop"
echo "Package windows 386 clash_sing_helper success: 'dist/windows-386.zip'"

env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/amd64/clash_sing_helper.exe' -DestinationPath 'dist/windows-amd64.zip' -Force -ErrorAction Stop"
echo "Package windows amd64 clash_sing_helper success: 'dist/windows-amd64.zip'"

env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/arm64/clash_sing_helper.exe' -DestinationPath 'dist/windows-arm64.zip' -Force -ErrorAction Stop"
echo "Package windows arm64 clash_sing_helper success: 'dist/windows-arm64.zip'"

echo "================================="
echo "产物已生成于 dist/。正式发版：打 tag 推送（git tag vX.Y.Z && git push origin vX.Y.Z），CI 自动编译并发布 Release"
