# build.sh 构建与发布解耦 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让 build.sh 默认只编译+打包,仅 `./build.sh release` 时才执行 GitHub 发布。

**Architecture:** build.sh 顶部解析第一个参数 `$1` 设置 `DO_RELEASE` 标志;原 release 段整段包进 `if [ "$DO_RELEASE" = "true" ]`,段首加 `gh` 存在性护栏(未装则报错退出);默认分支打印发布提示。CLAUDE.md 三处用法描述同步。

**Tech Stack:** bash(build.sh)、git、GitHub CLI(gh)、PowerShell(Compress-Archive,已就位)。

## Global Constraints

- 代码注释与 git commit 消息使用简体中文。
- `VERSION` 必须保持 `X.Y.Z` 三段纯数字格式(本次不改动 VERSION,但改动不得破坏此约束——`main.go` 的 version 子命令依赖此格式)。
- build.sh 换行为 LF(已由 `.gitattributes` 的 `*.sh text eol=lf` 强制,编辑时保持)。
- **所有 shell 命令须先 `cd /d/projs_dg/clash_sing_service`**(Bash 工具默认 cwd 为 clash_sing_app,不 cd 会找不到文件)。
- build.sh 无自动化测试框架;验证采用"手动执行 + 输出/状态检查"作为验收(见各 Task 的验收命令),不适用标准 TDD 红-绿循环。

## File Structure

- **Modify:** `build.sh` —— 顶部加参数解析(约行 10 后);release 段(行 75-92)条件化 + gh 护栏 + 默认提示。职责不变(构建+发布脚本),仅改触发逻辑。
- **Modify:** `CLAUDE.md` —— 行 15-18 用法块、行 27 发布说明同步。README.md 未提及 build.sh,不动。

---

### Task 1: build.sh 参数开关 + gh 护栏 + 默认提示

**Files:**
- Modify: `build.sh`(顶部参数解析 + 行 75-92 release 段改造)

**Interfaces:** N/A(脚本,无函数接口;`DO_RELEASE` 为脚本内局部变量)

- [ ] **Step 1: 顶部加参数解析**

在 `build.sh` 的 `LDFLAGS="..."` 块(当前行 7-10)之后、`echo "Building clash_sing_helper..."`(当前行 12)之前,插入:

```bash

# 解析参数：默认只构建；"release" 才发布
DO_RELEASE=false
[ "${1:-}" = "release" ] && DO_RELEASE=true
```

- [ ] **Step 2: release 段条件化 + gh 护栏 + 默认提示**

把当前 release 段(从打包段之后那个 `echo "================================="` 起,到文件末尾 `echo "Finish build clash_sing_helper"`)整段替换。

替换前(当前行 75-92):
```bash
echo "================================="
echo "Start release"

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

echo "Finish build clash_sing_helper"
```

替换后:
```bash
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
```

> gh 检查必须放在 `git tag` **之前**,这样未装 gh 时不会误创建 tag。

- [ ] **Step 3: 验证默认行为(不发布)**

Run(完整编译+打包,约 3-5 分钟):
```bash
cd /d/projs_dg/clash_sing_service && \
./build.sh 2>&1 | tee /tmp/build_default.log
```
Expected:7 个产物生成于 dist/;日志含 `产物已生成于 dist/。如需发布:./build.sh release`;日志**不含** `Start release`;HEAD 上无 `v0.0.5` tag。

验收检查:
```bash
cd /d/projs_dg/clash_sing_service && \
grep -q "如需发布：./build.sh release" /tmp/build_default.log && echo "✓ 默认提示OK" || echo "❌ 提示缺失" ; \
(grep -q "Start release" /tmp/build_default.log && echo "❌ 不应发布" || echo "✓ 未发布") ; \
(git tag --points-at HEAD | grep -q "^v0.0.5$" && echo "❌ 不应有 tag" || echo "✓ 无新 tag")
```

- [ ] **Step 4: 验证 release 护栏(本机未装 gh)**

> 先确认本机未装 gh:`cd /d/projs_dg/clash_sing_service && (command -v gh >/dev/null && echo "已装gh,跳过此步(会真发布)" || echo "未装gh,可安全验证护栏")`。当前本机未装 gh,可安全执行。

Run(再次完整编译+打包,约 3-5 分钟):
```bash
cd /d/projs_dg/clash_sing_service && \
./build.sh release 2>&1 | tee /tmp/build_release.log
```
Expected:日志含 `Start release`;日志含 `错误:发布需要 GitHub CLI (gh)`;脚本非零退出;HEAD 上**仍无** `v0.0.5` tag(gh 检查在 git tag 之前)。

验收检查:
```bash
cd /d/projs_dg/clash_sing_service && \
grep -q "发布需要 GitHub CLI" /tmp/build_release.log && echo "✓ gh 护栏触发" || echo "❌ 护栏未触发" ; \
(git tag --points-at HEAD | grep -q "^v0.0.5$" && echo "❌ gh 缺失时不应建 tag" || echo "✓ 无新 tag")
```

- [ ] **Step 5: 提交代码**

```bash
cd /d/projs_dg/clash_sing_service && \
git add build.sh && \
git commit -m 'feat: build.sh 默认只构建，./build.sh release 才发布'
```

---

### Task 2: CLAUDE.md 用法同步

**Files:**
- Modify: `CLAUDE.md`(行 15-18 用法块、行 27 发布说明)

**Interfaces:** N/A

- [ ] **Step 1: 更新构建用法块(行 15-18)**

替换前(当前行 15-18):
````
# 全平台交叉编译 + 打包 + GitHub Release（见 build.sh）
# 产物：darwin/linux × amd64/arm64，windows × amd64/arm64/386
./build.sh
````

替换后:
````
# 全平台交叉编译 + 打包（默认不发布）
# 产物：darwin/linux × amd64/arm64，windows × amd64/arm64/386
./build.sh            # 编译 + 打包
./build.sh release    # 编译 + 打包 + GitHub Release
````

- [ ] **Step 2: 更新发布说明(行 27)**

替换前:
```
- 发布走 **GitHub**（`gh release create`，仓库 `clash-sing/clash_sing_service`）。前置：本机需安装 `gh` CLI（`winget install --id GitHub.cli` 或 `scoop install gh`）并执行 `gh auth login`。**⚠️ 当前本机尚未安装 `gh`（2026-08-08 验证编译时确认），首次发布前需先补齐。**
```

替换后(补充"由 release 参数触发"+ gh 护栏说明):
```
- 发布由 `./build.sh release` **显式触发**（默认 `./build.sh` 只构建不发布）；走 **GitHub**（`gh release create`，仓库 `clash-sing/clash_sing_service`）。前置：本机需安装 `gh` CLI（`winget install --id GitHub.cli` 或 `scoop install gh`）并执行 `gh auth login`——release 段开头有 `command -v gh` 护栏，未装会清晰报错退出。**⚠️ 当前本机尚未安装 `gh`（2026-08-08 验证编译时确认），首次发布前需先补齐。**
```

- [ ] **Step 3: 提交文档**

```bash
cd /d/projs_dg/clash_sing_service && \
git add CLAUDE.md && \
git commit -m 'docs: CLAUDE.md 同步 build.sh release 触发方式'
```

---

## Self-Review

1. **Spec coverage:**
   - 参数开关(默认不发布、release 触发)→ Task 1 Step 1-2 ✓
   - gh 存在性护栏(在 git tag 前)→ Task 1 Step 2 ✓
   - 默认结尾提示 → Task 1 Step 2 ✓
   - CLAUDE.md 行 15/17/27 同步 → Task 2 Step 1-2 ✓
   - 验证三场景(默认不发布 / release 触发 / gh 缺失护栏)→ Task 1 Step 3-4 ✓
   - README 不动(spec 已确认未提及)✓
   无遗漏。

2. **Placeholder scan:** 无 TBD/TODO;所有 bash 代码块完整;commit message 完整。✓

3. **Naming consistency:** `DO_RELEASE` 变量在 Step 1 定义、Step 2 使用,一致。✓
