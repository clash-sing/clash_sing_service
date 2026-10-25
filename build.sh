#!/usr/bin/env bash
set -e

# Config
VERSION="0.0.8"

LDFLAGS="
-s -w
-X 'clash_sing_service/interval.Version=${VERSION}'
"

# 解析参数：默认只构建；"release" 才发布
DO_RELEASE=false
[ "${1:-}" = "release" ] && DO_RELEASE=true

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
echo "Package linux amd64 clash_sing_helper success: 'dist/linux-amd64.zip'"

tar -C .build/linux/arm64 -czf dist/linux-arm64.tar.gz clash_sing_helper
echo "Package linux arm64 clash_sing_helper success: 'dist/linux-arm64.zip'"

# 打包用 env -u PSModulePath 隔离：父进程若是 pwsh，会继承含 PowerShell 7 模块路径的 PSModulePath，
# Windows PowerShell 5.1 会先解析到 PS7 版 Microsoft.PowerShell.Archive（不兼容）且失败后不回退，导致 Compress-Archive 不可用
env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/386/clash_sing_helper.exe' -DestinationPath 'dist/windows-386.zip' -Force -ErrorAction Stop"
echo "Package windows 386 clash_sing_helper success: 'dist/windows-386.zip'"

env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/amd64/clash_sing_helper.exe' -DestinationPath 'dist/windows-amd64.zip' -Force -ErrorAction Stop"
echo "Package windows amd64 clash_sing_helper success: 'dist/windows-amd64.zip'"

env -u PSModulePath powershell.exe -NoProfile -Command "Compress-Archive -Path '.build/windows/arm64/clash_sing_helper.exe' -DestinationPath 'dist/windows-arm64.zip' -Force -ErrorAction Stop"
echo "Package windows arm64 clash_sing_helper success: 'dist/windows-arm64.zip'"

if [ "$DO_RELEASE" = "true" ]; then
  echo "================================="
  echo "Start release"

  # gh 护栏：未安装则清晰报错退出，避免崩在 gh release 那行
  if ! command -v gh >/dev/null 2>&1; then
    echo "错误：发布需要 GitHub CLI (gh)，未检测到。请先 winget install --id GitHub.cli 并 gh auth login" >&2
    exit 1
  fi

  git tag "v${VERSION}"
  git push origin "v${VERSION}"

  gh release create "v${VERSION}" \
    dist/darwin-amd64.tar.gz \
    dist/darwin-arm64.tar.gz \
    dist/linux-amd64.tar.gz \
    dist/linux-arm64.tar.gz \
    dist/windows-386.zip \
    dist/windows-amd64.zip \
    dist/windows-arm64.zip \
    --title "v${VERSION}" \
    --notes "[README](https://github.com/clash-sing/clash_sing_service/blob/v${VERSION}/README.md)"

  echo "Finish build clash_sing_helper (released v${VERSION})"
else
  echo "================================="
  echo "产物已生成于 dist/。如需发布：./build.sh release"
fi
