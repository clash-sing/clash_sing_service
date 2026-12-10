const path = require("path");
const { execSync } = require("child_process");
const sudo = require("sudo-prompt");

const isWin = process.platform === "win32";
const dirname = __dirname;
const currentExe = path.join(dirname, isWin ? "clash_sing_helper.exe" : "clash_sing_helper");
const latestExe = path.join(dirname, "latest", isWin ? "clash_sing_helper.exe" : "clash_sing_helper");

console.log("platform:", process.platform);
console.log("dirname:", dirname);
console.log("current exe:", currentExe);
console.log("latest exe:", latestExe);

// 将单个参数按平台转义：Windows 用双引号（"" 转义），Unix 用单引号（'\'' 转义，避免 sh -c 嵌套双引号冲突）
const quoteArg = (val) => {
  const s = String(val);
  return isWin
    ? `"${s.replace(/"/g, '""')}"`
    : `'${s.replace(/'/g, "'\\''")}'`;
};

// 将多个命令 cmds = [{exe: x1.exe, args: [xxx]}, {exe: x2.exe, args: []}] 构造成命令数组
const renderCMDs = (cmds) => {
  return cmds.map((cmd) => {
    const exe = quoteArg(cmd.exe);
    const args = (cmd.args || []).map(quoteArg).join(" ");
    return args ? `${exe} ${args}` : exe;
  });
};

// 获取状态
const getStatus = async (exe) => {
  const cmd = renderCMDs([
    {
      exe: exe,
      args: ["status"],
    },
  ]).join(" && ");
  const stdout = execSync(cmd, {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  return stdout.trim();
};

// 获取版本
const getVersion = async (exe) => {
  const cmd = renderCMDs([
    {
      exe: exe,
      args: ["version"],
    },
  ]).join(" && ");
  const stdout = execSync(cmd, {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  return stdout.trim();
};

const checkUpgrade = async () => {
  const currentVersion = Number(await getVersion(currentExe)); // 获取当前版本（纯数字格式）
  const latestVersion = Number(await getVersion(latestExe)); // 获取最新版本
  console.log("current version:", currentVersion);
  console.log("latest version:", latestVersion);
  if (Number.isNaN(currentVersion) || Number.isNaN(latestVersion)) {
    throw new Error(`invalid version: current=${currentVersion}, latest=${latestVersion}`);
  }
  if (currentVersion >= latestVersion) {
    // 比对版本 已是最新 跳过升级
    console.log("is latest, ignore");
    return;
  }
  const status = await getStatus(currentExe); // 获取当前执行状态
  console.log("status:", status);
  const cmds = []; // 开始构造需要执行的命令
  // if running do uninstall
  if (status === "running") {
    // 如果是执行中则需要对当前helper执行uninstall
    cmds.push({
      exe: currentExe,
      args: ["uninstall"],
    });
  }
  // if not win set exe
  if (!isWin) {
    // 如果是unix对最新版增加执行权限
    cmds.push({
      exe: "chmod",
      args: ["+x", latestExe],
    });
  }
  // replace exe
  if (isWin) {
    // 如果是win使用cmd /c copy /Y复制文件
    cmds.push({
      exe: "cmd",
      args: ["/c", "copy", "/Y", latestExe, currentExe],
    });
  } else {
    // 如果是unix使用cp -f复制文件
    cmds.push({
      exe: "cp",
      args: ["-f", latestExe, currentExe],
    });
  }
  // install
  // 对已覆盖更新的 currentExe 执行 install（helper.json 位于 currentExe 同目录）
  cmds.push({
    exe: currentExe,
    args: ["install"],
  });

  // run
  // 将 cmds 渲染并根据平台加入分割符号
  // Windows 使用 " ; "，Unix 使用 " && "
  const renderedCMD = renderCMDs(cmds).join(isWin ? " ; " : " && ");

  // Windows 通过 powershell 执行；Unix 由 sudo-prompt 直接交由 shell 执行
  const cmd = isWin
    ? `powershell -NoProfile -Command "${renderedCMD}"`
    : renderedCMD;

  console.log("upgrade cmd:", JSON.stringify(cmd));
  // 最后 使用提权工具去执行这最终的命令
  return new Promise((resolve, reject) => {
    sudo.exec(cmd, { name: "upgrade" }, (err) => {
      if (err) return reject(err);
      resolve();
    });
  });
};

checkUpgrade()
  .then(async () => {
    console.log("check upgrade success");
    const version = await getVersion(currentExe);
    const status = await getStatus(currentExe);
    console.log("upgrade after version:", version);
    console.log("upgrade after status:", status);
  })
  .catch((err) => {
    console.log("check upgrade failed:", err);
  });
