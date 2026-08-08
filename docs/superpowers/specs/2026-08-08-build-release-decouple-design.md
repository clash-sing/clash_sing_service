# 设计:build.sh 构建与发布解耦

- 日期:2026-08-08
- 工程:clash_sing_service
- 状态:已批准,待实现

## 背景与动机

`build.sh` 当前把「编译 + 打包 + 发布」耦合在一条流程里,且发布段(`git tag` / `git push` / `gh release create`)在执行脚本时**自动触发**。这带来三个问题:

1. **发布是不可逆的对外动作**(打 tag、推远端、建 GitHub Release),却默认执行,极易误触发。
2. **发布段依赖 `gh` CLI**,而本机尚未安装——导致 `build.sh` 在本机打包后必崩在 `gh release create`,脚本无法跑通。
3. **`git tag` 打在当前 HEAD 上**,若构建前 VERSION 改动未提交,tag 会挂在不含新版本号的旧 commit 上。

实证:验证编译产出物时,不得不 `sed '/^echo "Start release"/,$d' build.sh | bash` 临时截掉 release 段——正是耦合痛点的直接体现。

## 设计

### 核心行为

| 命令 | 行为 |
|------|------|
| `./build.sh` | 编译 + 打包(产物到 `.build/`、`dist/`),**不发布** |
| `./build.sh release` | 编译 + 打包 + 发布(`git tag` / `push` / `gh release`) |

### 实现要点(build.sh 改动约 10 行)

1. **顶部参数解析**(VERSION 定义之后):
   ```bash
   DO_RELEASE=false
   [ "${1:-}" = "release" ] && DO_RELEASE=true
   ```
2. **release 段整段包进 `if [ "$DO_RELEASE" = "true" ]`**:
   - 段首加 **gh 存在性护栏**:`command -v gh` 失败则清晰报错并 `exit 1`(提示安装 `gh` 并 `gh auth login`)。
   - 原 `git tag` / `git push` / `gh release create` 逻辑保持不变。
3. **默认(不发布)结尾提示**:`产物已生成于 dist/。如需发布:./build.sh release`。
4. 编译、打包、VERSION 注入逻辑**原样不动**。

### 文档同步(仅 CLAUDE.md)

README.md 未提及 build.sh,无需改动。CLAUDE.md 三处:

- 行 15「全平台交叉编译 + 打包 + GitHub Release」→ 改为「编译+打包;`./build.sh release` 才发布」
- 行 17 用法示例补充 `./build.sh release`
- 行 27 补充「发布由 `./build.sh release` 显式触发,默认不发布」

## 不做的(YAGNI)

- 不加工作区干净检查、不加 y/N 二次确认(已选「仅检查 gh」)。
- 不引入多平台 / 构建阶段选择参数(当前需求只是「要不要发布」)。

## 验证

- `./build.sh`:产物生成,无 tag/push/release,结尾出现发布提示。
- `./build.sh release`(在装好 gh 并登录的环境):产物生成 + tag/Release 创建。
- 本机未装 gh 时 `./build.sh release`:停在 gh 护栏,清晰报错,不执行 git tag。
