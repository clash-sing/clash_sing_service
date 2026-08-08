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

// 将多个命令cmds = [{exe:x1.exe, args:[xxx]},{exe:x2.exe, args:[]}] 构造成命令数组 ["x1.exe xxx", "x2.exe"]
const renderCMDs = (cmds) => {
  return cmds.map((cmd) => {
    // 处理命令
    const exe = isWin
      ? `"${cmd.exe.replace(/"/g, '""')}"` // win 将" 替换为""
      : `"${cmd.exe.replace(/"/g, '\\"')}"`; // unix 将" 替换为\"
    // 处理参数
    const args = cmd.args
      ?.map(
        (arg) =>
          isWin
            ? `"${String(arg).replace(/"/g, '""')}"` // win 将" 替换为""
            : `"${String(arg).replace(/"/g, '\\"')}"` // unix 将" 替换为\"
      )
      .join(" "); // 将多个参数使用空格拼接
    return `${exe} ${args ? " " + args : ""}`;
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
  return stdout.replace("\n", "");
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
  return stdout.replace("\n", "");
};

const checkUpgrade = async () => {
  const currentVersion = await getVersion(currentExe); // 获取当前版本
  const latestVersion = await getVersion(latestExe); // 获取最新版本
  console.log("current version:", currentVersion);
  console.log("latest version:", latestVersion);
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
      cmd: "cp",
      args: ["-f", latestExe, currentExe],
    });
  }
  // install
  // 最新文件执行install
  cmds.push({
    exe: latestExe,
    args: ["install"],
  });

  // run
  // 将cmds渲染并根据平台加入分割符号
  // 如果是win 使用 " ; " 来分割已格式化的命令
  // 如果是unix 使用 " && " 来分割已格式化的命令
  const renderedCMD = renderCMDs(cmds).join(isWin ? " ; " : " && ");

  // 如果是win 使用 powershell 来执行总命令
  // 如果是unix 使用 sh -c 来执行总命令
  const cmd = isWin
    ? `powershell -NoProfile -Command "${renderedCMD}"`
    : `sh -c "${renderedCMD}"`;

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
