/* 主界面：左侧导航（概览 / 控制台 / 设置）+ 右侧内容。
 *
 * 概览里是内嵌的 QSICK WebUI；控制台是 logs\console.log 的实时视图；
 * 设置放安装位置、下载源与环境状态。安装向导是独立小窗（/setup），不在这里。 */
"use strict";

const call = (name, ...args) => window.mygo.call(name, ...args);
const el = (id) => document.getElementById(id);
const state = {
  info: null, running: false, runStatus: null, updateBusy: false, view: "home",
  downloads: [], downloadSeen: new Set(), downloadUnread: false, downloadSeenReady: false,
  downloadActive: false,
};
let WEBUI_URL = "http://127.0.0.1:5754/";
let consoleFrozen = false;
const remoteExplorer = { kind: "parent", path: "", parent: "" };

/* ----------------------------------------------------------- 导航 */

function remember(key, value) {
  try { localStorage.setItem(key, value); } catch (error) { /* 隐私模式忽略 */ }
}

function recall(key) {
  try { return localStorage.getItem(key) || ""; } catch (error) { return ""; }
}

function showView(name) {
  state.view = name;
  remember("qsick.manager.view", name);
  if (name === "webui" && state.running && el("webui-frame").hidden) {
    loadWebUI();
  }
  if (name === "downloads") {
    state.downloadUnread = false;
    updateDownloadBadges(state.downloadActive);
    renderDownloads();
  }
  for (const button of document.querySelectorAll(".nav-item")) {
    button.classList.toggle("active", button.dataset.view === name);
  }
  for (const view of document.querySelectorAll(".view")) {
    view.hidden = view.id !== "view-" + name;
  }
}

/* ----------------------------------------------------------- 工具 */

function escapeHtml(value) {
  return String(value == null ? "" : value)
    .replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

function describe(error) {
  return (error && (error.message || error.error)) || String(error);
}

function nearBottom(box) {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 24;
}

function log(line) {
  const box = el("console");
  const follow = nearBottom(box);
  box.textContent += (box.textContent ? "\n" : "") + line;
  // 只在用户本来就在底部时跟随；往上翻看历史时别把他拽回去。
  if (follow) box.scrollTop = box.scrollHeight;
}

/* ----------------------------------------------------------- WebUI 内嵌 */

// 当前主题：manager 用 data-theme 控制，缺省表示跟随系统。
function currentTheme() {
  const value = document.documentElement.dataset.theme;
  return value === "light" || value === "dark" ? value : "system";
}

// 下载飞球：从消息缓存里的下载按钮出发，沿抛物线落到左侧“下载”。
function animateDownloadBall(fromX, fromY, toX, toY) {
  if (!(fromX > 0 && fromY > 0 && toX > 0 && toY > 0)) return;
  const ball = document.createElement("div");
  ball.className = "download-fly";
  ball.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 3v12"/><path d="m7 10 5 5 5-5"/><path d="M4 20h16"/></svg>';
  document.body.appendChild(ball);
  const peakX = (fromX + toX) / 2;
  const peakY = Math.min(fromY, toY) - Math.max(70, Math.abs(fromY - toY) * 0.45);
  const travel = 760;
  const animation = ball.animate([
    { transform: "translate(" + fromX + "px, " + fromY + "px) scale(.7)", opacity: 0 },
    { offset: .12, transform: "translate(" + fromX + "px, " + fromY + "px) scale(1)", opacity: 1 },
    { offset: .58, transform: "translate(" + peakX + "px, " + peakY + "px) scale(1.08)", opacity: 1 },
    { transform: "translate(" + toX + "px, " + toY + "px) scale(.45)", opacity: 0 },
  ], { duration: travel, easing: "cubic-bezier(.22,.75,.25,1)" });
  const finish = () => ball.remove();
  if (animation && animation.finished) animation.finished.then(finish, finish);
  else setTimeout(finish, travel);
}

// framePost 给 iframe 里的 QSICK WebUI 发消息（跨源，只能 postMessage）。
function framePost(message) {
  const frame = el("webui-frame");
  if (!frame || frame.hidden) return false;
  try {
    frame.contentWindow.postMessage(message, "*");
    return true;
  } catch (error) {
    return false;
  }
}

function syncFrameTheme() {
  framePost({ type: "qsick:theme", theme: currentTheme() });
}

// loadWebUI 从登录入口进：已登录时 QSICK 会 303 回首页，没登录就先落到密码页，
// 这样设了密码的安装不会只显示一个 401 的空页面。
async function loadWebUI() {
  try {
    WEBUI_URL = await call("Launcher.WebUIURL");
  } catch (error) { /* 用上一次的地址 */ }
  const frame = el("webui-frame");
  const base = WEBUI_URL.replace(/\/+$/, "");
  let entry = base + "/login?next=/";
  try {
    entry = await call("Launcher.WebUIEntryURL");
  } catch (error) { /* 用上面拼出来的登录入口 */ }
  // 管理器整页重载 / iframe 重载后回到上次停留的 QSICK 页面，而不是总览。
  const lastPath = recall("qsick.manager.webuiPath");
  if (lastPath.charAt(0) === "/" && lastPath.charAt(1) !== "/" && !lastPath.startsWith("/login")) {
    entry = base + lastPath;
  }
  // 旧版 QSICK 只发 X-Frame-Options / frame-ancestors 'self'：嵌进去只有"拒绝访问"。
  // 这种情况不再硬嵌，直接给"在浏览器打开"。
  let policy = { blocked: false, reason: "" };
  try {
    policy = await call("Launcher.WebUIFramePolicy");
  } catch (error) { /* 探测失败就按可嵌入处理 */ }
  if (policy.blocked) {
    frame.hidden = true;
    el("webui-empty").hidden = false;
    const hint = el("webui-empty").querySelector("p");
    if (hint) hint.textContent = "QSICK 的 WebUI 拒绝被嵌入（" + policy.reason + "）。点右上角「在浏览器打开」完成登录。";
    el("btn-webui-browser").hidden = false;
    el("webui-state").textContent = "无法内嵌：" + policy.reason;
    return;
  }
  el("btn-webui-browser").hidden = true;
  frame.dataset.booted = "1";
  frame.classList.remove("ready");
  frame.hidden = false;
  el("webui-empty").hidden = true;
  el("webui-state").textContent = "加载中 " + entry;
  frame.src = entry + (entry.includes("?") ? "&" : "?") + "_t=" + Date.now();
}

// refreshWebUI 让 iframe 自己刷新：重新导航会把它踢回 QSICK 的总览页。
function refreshWebUI() {
  if (framePost({ type: "qsick:reload" })) {
    el("webui-state").textContent = "已刷新 " + (WEBUI_URL || "");
    return;
  }
  loadWebUI();
}

function resetWebUI() {
  const frame = el("webui-frame");
  delete frame.dataset.booted;
  frame.hidden = true;
  frame.src = "about:blank";
  el("webui-empty").hidden = false;
  el("webui-state").textContent = "WebUI 未加载";
}

/* ----------------------------------------------------------- 渲染 */

function renderEnv(info) {
  const rows = [
    { label: "uv", ok: info.uv.ok, text: info.uv.version || "未安装" },
    { label: "Python", ok: info.python.ok, text: info.python.version || "未检测到" },
    {
      label: "QSICK",
      ok: info.qsick.installed,
      text: info.qsick.installed
        ? (info.qsick.mode === "source" ? "源码 " : "发布包 ") + (info.qsick.version || "")
        : "未安装",
    },
    {
      label: "QQ 客户端",
      ok: info.runtime.skipped || info.runtime.ready,
      text: info.runtime.skipped ? "签名模式已跳过" : (info.runtime.ready ? "已就绪" : "未下载"),
    },
  ];
  el("env-list").innerHTML = rows.map((row) => `
      <li>
        <span class="dot ${row.ok ? "ok" : "fail"}"></span>
        <span style="flex:1">${row.label}</span>
        <span class="muted">${escapeHtml(row.text)}</span>
      </li>`).join("");
  el("version").textContent = "v" + (info.version || "0.1.0");
}

// settingsDirty 在用户刚改了下拉、保存还没回来时置真。
//
// 轮询每 2.5 秒会把设置里的值写回下拉；如果不看这个标志，用户点开选一个源、
// 保存还没往返，下一轮轮询就把选择改回旧值——表现就是"选了一下又自动跳回默认"。
let settingsDirty = false;
// 保存串行化：多个开关连续切换时，后一次保存必须带着前一次的结果，
// 否则后到的响应会把先保存的开关又冲掉（表现就是几个开关来回波动）。
let settingsSaveChain = Promise.resolve();
let settingsSavesPending = 0;
// savedStartup 记录"服务端已确认"的两个启动开关，只有变化时才去同步计划任务。
let savedStartup = null;

// applyTheme 把设置里的主题落到 <html data-theme>；system 时交给 prefers-color-scheme。
function applyTheme(mode) {
  const root = document.documentElement;
  if (mode === "light" || mode === "dark") {
    root.dataset.theme = mode;
  } else {
    delete root.dataset.theme;
  }
}

function renderSettings(info) {
  applyTheme(info.settings.theme);
  if (settingsDirty) return;
  el("theme-mode").value = info.settings.theme || "system";
  el("startup-mode").value = validStartupMode(info.settings.startup_mode) ? info.settings.startup_mode : "";
  el("skip-update").checked = Boolean(info.settings.skip_update_check);
  const downloadDir = info.download_dir || "";
  el("download-dir-value").textContent = downloadDir || "系统下载文件夹";
  el("download-dir-value").title = downloadDir;
  el("start-with-windows").checked = Boolean(info.settings.start_with_windows);
  el("auto-start-qsick").checked = Boolean(info.settings.auto_start_qsick);
  savedStartup = {
    win: Boolean(info.settings.start_with_windows),
    qsick: Boolean(info.settings.auto_start_qsick),
  };
}

// renderDownloads 画下载历史。记录来自启动器自己维护的 downloads.json；
// 按钮都走 IPC，文件名/路径一律用 textContent，避免把下载内容当 HTML。
const DOWNLOAD_STATUS = {
  downloading: "下载中",
  done: "已完成",
  failed: "失败",
  canceled: "已取消",
  interrupted: "已中断",
};

function downloadButton(label, disabled, handler) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn ghost sm";
  button.textContent = label;
  button.disabled = Boolean(disabled);
  button.onclick = async () => {
    try {
      await handler();
    } catch (error) {
      showModal({ title: "操作失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
    }
  };
  return button;
}

function updateDownloadBadges(active) {
  const nav = el("nav-downloads");
  if (nav) nav.classList.toggle("is-downloading", Boolean(active));
  const dot = el("download-unread-dot");
  if (dot) dot.hidden = !state.downloadUnread;
}

// Poll the manager's download history even while another view is open:
// the red dot and the animated arrow need to react before the user visits
// the downloads page.
async function syncDownloads() {
  let entries = [];
  try {
    entries = await call("Launcher.Downloads");
  } catch (error) {
    return;
  }
  const active = entries.some((entry) => entry.status === "downloading");
  if (!state.downloadSeenReady) {
    for (const entry of entries) {
      if (entry.id && entry.status !== "downloading") state.downloadSeen.add(entry.id);
    }
    state.downloadSeenReady = true;
  } else {
    for (const entry of entries) {
      if (!entry.id || entry.status === "downloading" || state.downloadSeen.has(entry.id)) continue;
      state.downloadSeen.add(entry.id);
      if (state.view !== "downloads") state.downloadUnread = true;
    }
  }
  state.downloads = entries;
  state.downloadActive = active;
  updateDownloadBadges(active);
  if (state.view === "downloads") renderDownloads(entries);
}

async function renderDownloads(entriesOverride) {
  const list = el("download-list");
  if (!list) return;
  const dir = (state.info && state.info.download_dir) || "";
  el("download-dir-line").textContent = dir ? "保存到 " + dir : "保存到系统下载文件夹";
  el("download-dir-line").title = dir;
  let entries = entriesOverride;
  if (!entries) {
    try {
      entries = await call("Launcher.Downloads");
    } catch (error) {
      list.textContent = "读取下载记录失败：" + describe(error);
      return;
    }
  }
  list.innerHTML = "";
  if (!entries || entries.length === 0) {
    const empty = document.createElement("div");
    empty.className = "download-empty";
    empty.textContent = "还没有下载记录。";
    list.appendChild(empty);
    return;
  }
  for (const entry of entries) {
    const row = document.createElement("div");
    row.className = "download-row";

    const main = document.createElement("div");
    main.className = "download-main";
    const name = document.createElement("div");
    name.className = "download-name";
    name.textContent = entry.name || entry.path || "下载";
    name.title = entry.url || "";
    const meta = document.createElement("div");
    meta.className = "download-meta";
    const when = entry.started_at ? new Date(Number(entry.started_at)).toLocaleString() : "—";
    const status = DOWNLOAD_STATUS[entry.status] || entry.status || "";
    const statusSpan = document.createElement("span");
    statusSpan.className = "download-status " + (entry.status || "");
    statusSpan.textContent = status;
    meta.append(when + " · ", statusSpan);
    if (entry.size) meta.append(" · " + formatBytes(entry.size));
    const path = document.createElement("div");
    path.className = "download-path";
    path.textContent = entry.path || "";
    path.title = entry.error || entry.path || "";
    main.append(name, meta, path);

    const actions = document.createElement("div");
    actions.className = "download-actions";
    const id = entry.id;
    actions.append(
      downloadButton("浏览", !entry.exists, () => call("Launcher.RevealDownload", id)),
      downloadButton("打开", !entry.exists, () => call("Launcher.OpenDownload", id)),
      downloadButton("另存为", !entry.exists, async () => {
        const saved = await call("Launcher.SaveDownloadAs", id);
        if (saved) log("已另存为：" + saved);
      }),
    );
    row.append(main, actions);
    list.appendChild(row);
  }
}

// formatBytes 把字节数变成 "1.1 GB" 这类文案。
function formatBytes(bytes) {
  if (!bytes) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  return (unit === 0 ? String(value) : value.toFixed(value >= 100 ? 0 : 1)) + " " + units[unit];
}

// formatUptime 把秒数变成 "1 小时 3 分"。
function formatUptime(seconds) {
  if (!seconds || seconds < 0) return "—";
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days > 0) return days + " 天 " + hours + " 小时";
  if (hours > 0) return hours + " 小时 " + minutes + " 分";
  if (minutes > 0) return minutes + " 分 " + (seconds % 60) + " 秒";
  return (seconds % 60) + " 秒";
}

// renderInfo 填概览页的版本信息卡片。
function renderInfo(info) {
  el("info-launcher").textContent = "v" + (info.version || "?");
  el("info-dir").textContent = info.install_dir || "未选择";
  el("info-dir").title = info.install_dir || "";
  el("info-startup-mode").textContent = info.settings.startup_mode === "signature"
    ? "签名模式"
    : (info.settings.startup_mode === "normal" ? "常规模式" : "未选择");
  el("info-theme").textContent = { system: "跟随系统", light: "浅色", dark: "深色" }[info.settings.theme || "system"];
  const build = info.build || {};
  el("info-build").textContent = build.go
    ? build.go.replace("go", "Go ") + (build.revision ? " · " + build.revision : "")
    : "—";

  el("info-qsick").textContent = info.qsick.installed ? (info.qsick.version || "未知") : "未安装";
  el("info-qsick-mode").textContent = info.qsick.installed
    ? (info.qsick.mode === "source" ? "源码运行" : "发布包")
    : "—";
  el("info-commit").textContent = info.qsick.commit || "—";

  el("info-python").textContent = info.python.ok ? info.python.version : "未检测到";
  el("info-uv").textContent = info.uv.ok ? info.uv.version : "未安装";
  el("info-git").textContent = info.git && info.git.ok ? info.git.version : "未安装";
  el("info-python").title = info.python.path || "";
  el("info-uv").title = info.uv.path || "";

  // 天气 / 位置 / 网络
  const net = info.net || {};
  if (!net.ready) {
    for (const id of ["info-weather", "info-temp", "info-feels", "info-humwind", "info-highlow", "info-city", "info-region", "info-coord", "info-tz", "info-online", "info-ip", "info-isp", "info-latency", "info-net-updated"]) {
      el(id).textContent = "获取中…";
    }
  } else {
    el("info-weather").textContent = net.has_weather ? net.weather_text : "—";
    el("info-temp").textContent = net.has_weather ? net.temp.toFixed(1) + " °C" : "—";
    el("info-feels").textContent = net.has_weather ? net.feels.toFixed(1) + " °C" : "—";
    el("info-humwind").textContent = net.has_weather
      ? Math.round(net.humidity) + " % / " + net.wind.toFixed(1) + " km/h"
      : "—";
    el("info-highlow").textContent = net.has_weather
      ? net.low.toFixed(0) + " ~ " + net.high.toFixed(0) + " °C"
      : "—";
    el("info-city").textContent = net.city || "—";
    el("info-region").textContent = net.region || net.country || "—";
    el("info-coord").textContent = net.lat || net.lon
      ? net.lat.toFixed(3) + ", " + net.lon.toFixed(3)
      : "—";
    el("info-tz").textContent = net.timezone || "—";
    el("info-online").textContent = net.online ? "在线" : "离线 / 无法获取";
    el("info-ip").textContent = net.ip || "—";
    el("info-isp").textContent = net.isp || "—";
    el("info-isp").title = net.isp || "";
    el("info-latency").textContent = net.online && net.latency_ms ? net.latency_ms + " ms" : "—";
    el("info-net-updated").textContent = net.updated_at
      ? new Date(net.updated_at * 1000).toLocaleTimeString()
      : "—";
  }

  // 更新卡
  el("info-update-local").textContent = info.qsick.installed
    ? (info.qsick.commit || info.qsick.version || "未知")
    : "—";
  const hasUpdate = Boolean(info.update && info.update.checked && info.update.has_update);
  el("btn-check-update").textContent = state.updateBusy
    ? "更新中…"
    : (hasUpdate ? "立即更新" : "检查更新");
  el("btn-check-update").disabled = state.updateBusy;
  el("btn-check-update").title = "";
  el("info-update-latest").textContent = info.update && info.update.checked
    ? (info.update.has_update ? info.update.latest : "已是最新")
    : "未检查";
  el("info-update-checked").textContent = state.updateCheckedAt
    ? new Date(state.updateCheckedAt).toLocaleTimeString()
    : "—";

  // Manager 自身更新卡：比较运行中的 exe 与最新 release 的 QSICK-Manager.exe。
  const manager = (info && info.manager) || {};
  el("info-manager-sha").textContent = manager.current_sha256 || "—";
  el("info-manager-sha").title = manager.current_sha256 || "";
  el("info-manager-latest").textContent = manager.checking
    ? "检查中…"
    : (manager.error ? "检查失败" : (manager.checked
      ? (manager.has_update ? (manager.latest_sha256 || "有新版本") : "已是最新")
      : "未检查"));
  el("info-manager-latest").title = manager.error || manager.latest_sha256 || "";
  el("info-manager-tag").textContent = manager.tag || "—";
  const managerButton = el("btn-manager-update");
  managerButton.textContent = manager.downloading
    ? "下载中…"
    : (manager.has_update ? "下载更新" : "检查更新");
  managerButton.disabled = Boolean(manager.checking || manager.downloading);
  const managerStatus = el("manager-update-status");
  managerStatus.textContent = manager.error
    ? manager.error
    : (manager.downloading
      ? "正在下载更新…"
      : (manager.downloaded_path ? "已下载：" + manager.downloaded_path : ""));

  el("info-webui").textContent = (info.webui && info.webui.url) || "—";
  el("info-onebot").textContent = info.onebot && info.onebot.port
    ? "ws://127.0.0.1:" + info.onebot.port + "/"
    : "—";
}

function renderInstallDir(info) {
  const dir = info.install_dir;
  el("install-dir-line").textContent = dir || "尚未选择安装目录";
  el("install-dir-line").title = dir || "";
  renderSettings(info);
  el("btn-start").disabled = !info.qsick.installed;
}

// renderRun 按运行状态决定按钮：
//   - 启动：没装 QSICK、或已经在跑（自己启动或外部实例）时禁用
//   - 停止：只有"启动器自己拉起的子进程"能停；外部实例禁用它并说明原因
function renderRun(status) {
  state.running = status.running;
  state.runStatus = status;
  const installed = Boolean(state.info && state.info.qsick.installed);
  const start = el("btn-start");
  start.disabled = !installed || status.running;
  start.title = !installed
    ? "安装目录里没有可用的 QSICK，先走安装向导"
    : status.running ? status.hint : "启动 QSICK";
  el("btn-stop").disabled = !status.ours;
  el("btn-stop").title = status.external ? "这不是启动器启动的实例，无法从这里停止" : "";
  el("btn-restart").disabled = !installed || (status.running && !status.ours);
  // 标签只放短状态，完整原因放 title（长句会把头部撑开、也显得没对齐）。
  el("run-state").textContent = status.external ? "外部实例运行中" : status.ours ? "运行中" : "未运行";
  el("run-state").title = status.hint;
  const overviewDot = el("overview-status");
  if (overviewDot) {
    overviewDot.classList.toggle("on", Boolean(status.running));
    overviewDot.title = status.running ? "QSICK 正在运行" : "QSICK 未运行";
    overviewDot.setAttribute("aria-label", overviewDot.title);
  }
  if (!status.running) el("webui-state").textContent = "QSICK 未运行";

  // 上次停在 WebUI 页、但启动时 QSICK 还没起来：等它起来后补一次加载。
  if (state.view === "webui" && status.running && !el("webui-frame").dataset.booted) {
    loadWebUI();
  }
}

/* ----------------------------------------------------------- 弹窗 */

async function loadAnnouncement() {
  const target = el("info-announcement");
  if (!target) return;
  try {
    const text = String(await call("Launcher.Announcement") || "").trim();
    target.textContent = text || "暂无公告";
  } catch (error) {
    target.textContent = "公告加载失败，请稍后重试";
  }
}

function showModal({ title, body, actions }) {
  el("modal-title").textContent = title;
  el("modal-body").textContent = body || "";
  el("modal-actions").innerHTML = "";
  for (const action of actions || []) {
    const button = document.createElement("button");
    button.className = "btn " + (action.kind || "");
    button.textContent = action.label;
    button.onclick = () => { el("modal").hidden = true; action.onClick && action.onClick(); };
    el("modal-actions").appendChild(button);
  }
  el("modal").hidden = false;
}

/* ----------------------------------------------------------- 启动模式 */

// 启动模式：常规模式使用 LinuxQQ 客户端；签名模式不依赖 LinuxQQ 客户端，启动时追加 --signature。
// 配置里没有 startup_mode 键时（老配置/新安装），启动界面必须先让用户二选一并立即保存。
function validStartupMode(mode) {
  return mode === "normal" || mode === "signature";
}

let startupPromptOpen = false;

function promptStartupMode(force = false) {
  if (startupPromptOpen && !force) return;
  startupPromptOpen = true;
  showModal({
    title: "选择启动模式",
    body: "启动 QSICK 前需要先确定启动模式。常规模式使用 QQ 客户端；签名模式不依赖 QQ 客户端，启动时会向 QSICK 传递 --signature 参数。之后可在「设置」里随时更改。",
    actions: [
      { label: "常规模式", onClick: () => chooseStartupMode("normal") },
      { label: "签名模式", kind: "primary", onClick: () => chooseStartupMode("signature") },
    ],
  });
}

async function chooseStartupMode(mode) {
  try {
    await call("Launcher.SetStartupMode", mode);
    startupPromptOpen = false;
    el("startup-mode").value = mode;
    log("启动模式：" + (mode === "signature" ? "签名模式" : "常规模式"));
    await refresh();
  } catch (error) {
    log("保存启动模式失败：" + describe(error));
    showModal({
      title: "保存启动模式失败",
      body: describe(error),
      actions: [{ label: "知道了", kind: "primary", onClick: () => promptStartupMode(true) }],
    });
  }
}

// syncStartupModeModal 只在配置里确实没有 startup_mode 键时提示；
// startupPromptOpen 防止每次轮询都重新弹窗。
function syncStartupModeModal(info) {
  // 另一个窗口（向导/主界面）选好模式后，把这边可能残留的提示关掉。
  if (validStartupMode(info.settings.startup_mode)) {
    if (startupPromptOpen && el("modal-title").textContent === "选择启动模式") {
      el("modal").hidden = true;
    }
    startupPromptOpen = false;
    return;
  }
  if (startupPromptOpen || !info.startup_mode_missing) return;
  if (document.visibilityState !== "visible") return;
  promptStartupMode();
}

// ensureStartupMode 在真正启动/重启前确认模式已知；未知就弹窗并返回 false。
async function ensureStartupMode() {
  const known = (info) => validStartupMode(info && info.settings && info.settings.startup_mode);
  let info = state.info;
  if (!known(info)) {
    // 刚开始加载时 state.info 可能还是空的：查一次新鲜状态，避免误弹提示。
    try {
      info = await call("Launcher.Info");
      state.info = info;
    } catch (error) { /* 查不到就按未知处理 */ }
  }
  const mode = info && info.settings && info.settings.startup_mode;
  if (validStartupMode(mode)) return true;
  promptStartupMode(true);
  return false;
}

// 托盘「启动 QSICK」在模式未知时由 main.go 调这里强制弹窗。
window.promptStartupMode = () => promptStartupMode(true);

/* ----------------------------------------------------------- 刷新 */

async function refresh() {
  try {
    state.info = await call("Launcher.Info");
    renderInfo(state.info);
    renderEnv(state.info);
    renderInstallDir(state.info);
    renderRun(await call("Launcher.RunState"));
    await syncDownloads();
    const progress = await call("Launcher.Progress");
    if (progress.error) el("webui-state").textContent = "失败：" + progress.error;
    if (state.updateBusy && !progress.running) {
      state.updateBusy = false;
      renderInfo(state.info);
    }
    if (!consoleFrozen) {
      const lines = await call("Launcher.Console");
      const text = lines.join("\n");
      if (el("console").textContent !== text) {
        const box = el("console");
        const follow = nearBottom(box);
        box.textContent = text;
        if (follow) box.scrollTop = box.scrollHeight;
      }
    }
    syncStartupModeModal(state.info);
    } catch (error) {
    log("读取状态失败：" + describe(error));
  }
}

/* ----------------------------------------------------------- 操作 */

async function start() {
  if (!(await ensureStartupMode())) return;
  try {
    const url = await call("Launcher.Start");
    log("QSICK 已启动：" + url);
    for (let attempt = 0; attempt < 40; attempt += 1) {
      await new Promise((resolve) => setTimeout(resolve, 500));
      try {
        const response = await fetch(url, { cache: "no-store" });
        if (response.ok) break;
      } catch (error) { /* 还没起来 */ }
    }
    await loadWebUI();
    showView("webui");
  } catch (error) {
    log("启动失败：" + describe(error));
    showModal({ title: "启动失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  }
  await refresh();
}

async function stop() {
  try {
    await call("Launcher.Stop");
    resetWebUI();
    log("已停止 QSICK");
  } catch (error) {
    log("停止失败：" + describe(error));
  }
  await refresh();
}

async function restart() {
  if (!(await ensureStartupMode())) return;
  try {
    await call("Launcher.Restart");
    log("已重启 QSICK");
    await loadWebUI();
  } catch (error) {
    log("重启失败：" + describe(error));
  }
  await refresh();
}

async function checkForUpdates() {
  try {
    log("开始检查更新");
    await call("Launcher.CheckUpdate");
    state.updateCheckedAt = Date.now();
    await refresh();
  } catch (error) {
    showModal({ title: "检查更新失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  }
}

async function beginUpdate() {
  if (state.updateBusy) return;
  state.updateBusy = true;
  renderInfo(state.info);
  try {
    log("开始更新 QSICK");
    await call("Launcher.InstallQSICK");
  } catch (error) {
    state.updateBusy = false;
    renderInfo(state.info);
    log("更新失败：" + describe(error));
    showModal({ title: "更新失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  }
}

async function updateNow() {
  if (state.updateBusy) return;
  const info = state.info;
  if (!info || !info.update || !info.update.checked || !info.update.has_update) {
    await checkForUpdates();
    return;
  }
  let status = state.runStatus;
  if (!status) {
    try { status = await call("Launcher.RunState"); } catch (error) { status = null; }
  }
  if (!status || !status.running) {
    await beginUpdate();
    return;
  }
  if (!status.ours) {
    showModal({
      title: "无法终止 QSICK",
      body: "QSICK 当前由外部实例运行，启动器无法停止它。请手动关闭该实例后再点「立即更新」。",
      actions: [{ label: "知道了", kind: "primary" }],
    });
    return;
  }
  showModal({
    title: "终止 QSICK 并更新？",
    body: "QSICK 正在运行。更新前需要先终止该进程，更新完成后可手动重新启动。",
    actions: [
      { label: "取消" },
      { label: "终止并更新", kind: "primary", onClick: async () => {
        try {
          await call("Launcher.Stop");
          resetWebUI();
          log("已停止 QSICK，开始更新");
          await beginUpdate();
        } catch (error) {
          log("终止 QSICK 失败：" + describe(error));
          showModal({ title: "终止失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
        }
      } },
    ],
  });
}

function remoteExplorerError(message) {
  const node = el("ssh-explorer-error");
  if (node) node.textContent = message || "";
}

function renderRemoteExplorer(listing) {
  remoteExplorer.path = listing.path || "";
  remoteExplorer.parent = listing.parent || "";
  if (el("ssh-explorer-path")) el("ssh-explorer-path").value = remoteExplorer.path;
  const list = el("ssh-explorer-list");
  if (!list) return;
  list.textContent = "";
  const dirs = listing.dirs || [];
  if (!dirs.length) {
    const empty = document.createElement("div");
    empty.className = "ssh-explorer-empty";
    empty.textContent = "这个目录下没有子目录";
    list.appendChild(empty);
    return;
  }
  dirs.forEach(function (item) {
    const row = document.createElement("button");
    row.type = "button";
    row.className = "ssh-dir-row";
    row.innerHTML = '<span class="ico">▸</span><span class="name"></span>';
    row.querySelector(".name").textContent = item.name;
    row.onclick = function () { loadRemoteExplorer(item.path); };
    list.appendChild(row);
  });
}

async function loadRemoteExplorer(path) {
  remoteExplorerError("读取目录中…");
  try {
    const listing = await call("Launcher.RemoteDirs", path || "");
    remoteExplorerError("");
    renderRemoteExplorer(listing || {});
  } catch (error) {
    remoteExplorerError(describe(error));
  }
}

function openRemoteExplorer(kind) {
  remoteExplorer.kind = kind;
  if (el("ssh-explorer-title")) {
    el("ssh-explorer-title").textContent = kind === "qsick"
      ? "选择已有 QSICK 目录"
      : "选择部署上级目录";
  }
  if (el("ssh-explorer")) el("ssh-explorer").hidden = false;
  if (el("ssh-explorer-select")) {
    el("ssh-explorer-select").textContent = kind === "qsick" ? "使用此目录" : "选择此上级目录";
  }
  loadRemoteExplorer("");
}

function closeRemoteExplorer() {
  if (el("ssh-explorer")) el("ssh-explorer").hidden = true;
  remoteExplorerError("");
}

async function confirmRemoteExplorer() {
  const button = el("ssh-explorer-select");
  if (button) button.disabled = true;
  try {
    if (remoteExplorer.kind === "qsick") {
      await call("Launcher.UseExistingQSICKDir", remoteExplorer.path);
      log("使用已有 QSICK 目录：" + remoteExplorer.path);
    } else {
      await call("Launcher.SetParentDir", remoteExplorer.path);
      log("部署上级目录：" + remoteExplorer.path);
    }
    closeRemoteExplorer();
    state.missingShown = false;
    await refresh();
  } catch (error) {
    remoteExplorerError(describe(error));
  } finally {
    if (button) button.disabled = false;
  }
}

async function chooseDir() {
  openRemoteExplorer("parent");
}

// settingsFromForm 读的是控件当前值，并且把每一项都带上。
//
// 后端 SaveSettings 是整体替换：少传一个布尔字段，它就会被零值覆盖。之前切换一个
// 开关会顺手把另外几个开关关掉，就是这个原因。
function settingsFromForm() {
  const current = (state.info && state.info.settings) || {};
  return {
    install_dir: state.info ? state.info.install_dir : "",
    qsick_source: current.qsick_source || "github",
    runtime_source: current.runtime_source || "gh-v4",
    uv_mirror: current.uv_mirror || "tsinghua",
    theme: el("theme-mode").value,
    skip_update_check: el("skip-update").checked,
    start_with_windows: el("start-with-windows").checked,
    auto_start_qsick: el("auto-start-qsick").checked,
    download_dir: current.download_dir || "",
    // 后端整体替换设置；未选择时传空串（后端会保持未知并省略，不会默认成 normal）。
    startup_mode: validStartupMode(el("startup-mode").value)
      ? el("startup-mode").value
      : (current.startup_mode || ""),
  };
}

// queueSettingsSave 串行保存：每次执行时重新读控件，所以后一次总能带上最新的全部开关。
function queueSettingsSave() {
  settingsDirty = true;
  settingsSavesPending += 1;
  settingsSaveChain = settingsSaveChain
    .then(async () => {
      const settings = settingsFromForm();
      const startup = {
        win: settings.start_with_windows,
        qsick: settings.auto_start_qsick,
      };
      const changed = !savedStartup ||
        savedStartup.win !== startup.win ||
        savedStartup.qsick !== startup.qsick;
      // 先同步计划任务：它失败（比如没有管理员权限）时不要先落盘，避免
      // "开关显示已开、实际没注册任务"的不一致。
      if (changed) {
        await call("Launcher.SetStartupOptions", startup.win, startup.qsick);
        savedStartup = startup;
      }
      await call("Launcher.SaveSettings", settings);
    })
    .catch((error) => {
      log("保存设置失败：" + describe(error));
      if (savedStartup) {
        el("start-with-windows").checked = savedStartup.win;
        el("auto-start-qsick").checked = savedStartup.qsick;
      }
    })
    .finally(() => {
      settingsSavesPending -= 1;
      if (settingsSavesPending === 0) {
        settingsDirty = false;
        refresh();
      }
    });
}

/* ----------------------------------------------------------- 快速接入配置 */

let quickConfigPending = "";

function setQuickConfigStatus(text, bad) {
  const node = el("quick-config-status");
  if (!node) return;
  node.textContent = text;
  node.style.color = bad ? "var(--danger, #e5484d)" : "";
}

async function loadQuickConfigOptions() {
  const select = el("quick-config-option");
  if (!select) return;
  try {
    const options = await call("Launcher.QuickConfigOptions");
    select.innerHTML = "";
    for (const option of options || []) {
      const item = document.createElement("option");
      item.value = option.id;
      item.textContent = option.label || option.id;
      item.dataset.description = option.description || "";
      select.appendChild(item);
    }
    if (!select.options.length) {
      setQuickConfigStatus("没有可用的快速接入选项", true);
      el("btn-quick-config").disabled = true;
      return;
    }
    select.selectedIndex = 0;
    if (typeof refreshSelect === "function") refreshSelect(select);
    setQuickConfigStatus(select.selectedOptions[0].dataset.description || "");
  } catch (error) {
    setQuickConfigStatus("读取快速接入选项失败：" + describe(error), true);
    el("btn-quick-config").disabled = true;
  }
}

function quickAccountLabel(account) {
  const name = (account.nickname || "").trim() || account.uin;
  return name + "（" + account.uin + "）";
}

async function applyQuickConfig(option, account) {
  setQuickConfigStatus("正在写入 " + quickAccountLabel(account) + "…");
  try {
    const result = await call("Launcher.QuickConfigApply", option, account.uin);
    const action = result.added ? "已新增" : "已更新";
    setQuickConfigStatus(action + "：" + result.option + " → " + quickAccountLabel(account));
    showModal({
      title: "快速接入配置完成",
      body: action + "「" + (result.option || option) + "」到 " + quickAccountLabel(account) + "。\n" + (result.path || ""),
      actions: [{ label: "知道了", kind: "primary" }],
    });
    return true;
  } catch (error) {
    setQuickConfigStatus("写入失败：" + describe(error), true);
    showModal({ title: "写入失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
    return false;
  }
}

function openQuickAccountChooser(option, accounts) {
  quickConfigPending = option;
  const select = el("quick-account-select");
  select.innerHTML = "";
  for (const account of accounts) {
    const item = document.createElement("option");
    item.value = account.uin;
    item.textContent = quickAccountLabel(account);
    item.dataset.nickname = account.nickname || "";
    select.appendChild(item);
  }
  if (typeof refreshSelect === "function") refreshSelect(select);
  el("quick-account-modal").hidden = false;
}

async function runQuickConfig() {
  const option = el("quick-config-option").value;
  if (!option) {
    setQuickConfigStatus("请选择接入方式", true);
    return;
  }
  const button = el("btn-quick-config");
  button.disabled = true;
  setQuickConfigStatus("正在检查在线账号…");
  try {
    const accounts = await call("Launcher.QuickConfigAccounts");
    if (!accounts || !accounts.length) {
      setQuickConfigStatus("没有检测到在线账号", true);
      showModal({
        title: "没有在线账号",
        body: "请先启动 QSICK 并登录一个 QQ 账号，再回来配置。",
        actions: [{ label: "知道了", kind: "primary" }],
      });
      return;
    }
    if (accounts.length === 1) {
      await applyQuickConfig(option, accounts[0]);
      return;
    }
    openQuickAccountChooser(option, accounts);
  } catch (error) {
    setQuickConfigStatus("检查在线账号失败：" + describe(error), true);
    showModal({ title: "检查在线账号失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  } finally {
    button.disabled = false;
  }
}

/* ----------------------------------------------------------- 绑定 */

el("logo").src = "icon.png";

// 自绘标题栏：最小化 / 最大化 / 关闭（关闭 = 收进托盘，见 main.go 的 OnClose）
const win = window.mygo.window;
el("win-min").onclick = () => win.minimize();
el("win-max").onclick = () => win.toggleMaximize();
el("win-close").onclick = () => win.close();
for (const button of document.querySelectorAll(".nav-item")) {
  button.onclick = () => showView(button.dataset.view);
}
el("btn-start").onclick = start;
el("btn-stop").onclick = stop;
el("btn-restart").onclick = restart;
el("btn-webui-load").onclick = loadWebUI;
el("btn-webui-refresh").onclick = refreshWebUI;
el("btn-webui-browser").onclick = () => call("Launcher.OpenWebUIInBrowser").catch((error) => log("打开浏览器失败：" + describe(error)));
el("btn-check-update").onclick = updateNow;
el("btn-manager-update").onclick = async () => {
  const manager = (state.info && state.info.manager) || {};
  try {
    if (manager.has_update) {
      log("开始下载 Manager 更新");
      await call("Launcher.DownloadManagerUpdate");
    } else {
      log("开始检查 Manager 更新");
      await call("Launcher.CheckManagerUpdate");
    }
    await refresh();
  } catch (error) {
    showModal({ title: "Manager 更新失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  }
};

for (const [id, method] of [
  ["btn-open-dir", "Launcher.OpenInstallDir"],
  ["btn-open-config", "Launcher.OpenConfig"],
  ["btn-open-logs", "Launcher.OpenLogsDir"],
]) {
  el(id).onclick = () => call(method).catch((error) => log("打开失败：" + describe(error)));
}

el("btn-site").onclick = () => call("Launcher.OpenSite").catch((error) => log("打开站点失败：" + describe(error)));
el("btn-join-group").onclick = () => call("Launcher.OpenGroup").catch((error) => log("打开群链接失败：" + describe(error)));
el("btn-repo").onclick = () => call("Launcher.OpenRepository").catch((error) => log("打开仓库失败：" + describe(error)));
el("btn-console-clear").onclick = () => { el("console").textContent = ""; };
el("btn-choose-dir").onclick = chooseDir;
// SSH 版本没有本地下载历史，也没有“在 Windows 资源管理器打开远程目录”这种动作。
// 这些纯本地入口先隐藏，避免点下去没有任何反馈。
for (const id of ["nav-downloads", "btn-open-downloads", "btn-choose-download-dir", "btn-open-dir", "btn-open-config", "btn-open-logs"]) {
  if (el(id)) el(id).hidden = true;
}
if (el("btn-choose-existing-dir")) el("btn-choose-existing-dir").onclick = () => openRemoteExplorer("qsick");
if (el("ssh-explorer-close")) el("ssh-explorer-close").onclick = closeRemoteExplorer;
if (el("ssh-explorer-cancel")) el("ssh-explorer-cancel").onclick = closeRemoteExplorer;
if (el("ssh-explorer-select")) el("ssh-explorer-select").onclick = confirmRemoteExplorer;
if (el("ssh-explorer-up")) el("ssh-explorer-up").onclick = () => {
  if (remoteExplorer.parent && remoteExplorer.parent !== remoteExplorer.path) loadRemoteExplorer(remoteExplorer.parent);
};
if (el("ssh-explorer-go")) el("ssh-explorer-go").onclick = () => loadRemoteExplorer(el("ssh-explorer-path") ? el("ssh-explorer-path").value.trim() : "");
if (el("ssh-explorer-path")) el("ssh-explorer-path").onkeydown = function (event) {
  if (event.key === "Enter") loadRemoteExplorer(this.value.trim());
};
if (el("ssh-explorer")) el("ssh-explorer").onclick = (event) => {
  if (event.target === el("ssh-explorer")) closeRemoteExplorer();
};
el("start-with-windows").onchange = queueSettingsSave;
el("auto-start-qsick").onchange = queueSettingsSave;
el("startup-mode").onchange = () => {
  const mode = el("startup-mode").value;
  if (!validStartupMode(mode)) {
    // 模式不能清空：恢复到已保存的值，并要求重新选择。
    const saved = (state.info && state.info.settings && state.info.settings.startup_mode) || "";
    el("startup-mode").value = validStartupMode(saved) ? saved : "";
    promptStartupMode(true);
    return;
  }
  queueSettingsSave();
};

el("skip-update").onchange = queueSettingsSave;

el("theme-mode").onchange = () => {
  // 主题即时生效，再落盘（保存失败也只是下次启动回到旧值）。
  applyTheme(el("theme-mode").value);
  syncFrameTheme();
  queueSettingsSave();
};

el("btn-open-downloads").onclick = () => {
  call("Launcher.OpenDownloadsFolder").catch((error) => log("打开下载文件夹失败：" + describe(error)));
};

el("btn-choose-download-dir").onclick = async () => {
  try {
    const dir = await call("Launcher.ChooseDownloadDir");
    if (dir) {
      log("默认下载位置：" + dir);
      await refresh();
    }
  } catch (error) {
    showModal({ title: "更改下载位置失败", body: describe(error), actions: [{ label: "知道了", kind: "primary" }] });
  }
};

window.addEventListener("message", (event) => {
  const frame = el("webui-frame");
  if (!frame || event.source !== frame.contentWindow) return;
  const data = event.data || {};
  if (data.type === "qsick:download") {
    const x = Number(data.x);
    const y = Number(data.y);
    const nav = el("nav-downloads");
    if (!nav || !Number.isFinite(x) || !Number.isFinite(y)) return;
    const frameRect = frame.getBoundingClientRect();
    const targetRect = nav.getBoundingClientRect();
    animateDownloadBall(
      frameRect.left + x, frameRect.top + y,
      targetRect.left + targetRect.width / 2, targetRect.top + targetRect.height / 2,
    );
    nav.classList.add("is-downloading");
    setTimeout(() => { syncDownloads(); }, 900);
    return;
  }
  if (data.type !== "qsick:location") return;
  const path = String(data.path || "");
  if (path.charAt(0) !== "/" || path.charAt(1) === "/" || path.startsWith("/login")) return;
  remember("qsick.manager.webuiPath", path);
});

el("webui-frame").addEventListener("load", () => {
  const frame = el("webui-frame");
  if (frame.src === "about:blank") return;
  frame.classList.add("ready");
  el("webui-state").textContent = "已加载 " + (WEBUI_URL || "");
  syncFrameTheme();
});
el("modal").onclick = (event) => {
  if (event.target !== el("modal")) return;
  // 启动模式必须二选一，点遮罩不能把提示关掉。
  const title = el("modal-title").textContent;
  if (title === "选择启动模式" || title === "保存启动模式失败") return;
  el("modal").hidden = true;
};

el("btn-quick-config").onclick = runQuickConfig;
el("quick-config-option").onchange = () => {
  const selected = el("quick-config-option").selectedOptions[0];
  setQuickConfigStatus(selected && selected.dataset.description || "");
};
el("quick-account-cancel").onclick = () => { el("quick-account-modal").hidden = true; };
el("quick-account-modal").onclick = (event) => {
  if (event.target === el("quick-account-modal")) el("quick-account-modal").hidden = true;
};
el("quick-account-confirm").onclick = async () => {
  const select = el("quick-account-select");
  const selected = select.selectedOptions[0];
  const option = quickConfigPending;
  el("quick-account-modal").hidden = true;
  if (!select.value || !option || !selected) return;
  await applyQuickConfig(option, {
    uin: select.value,
    nickname: selected.dataset.nickname || "",
  });
};
loadQuickConfigOptions();

enhanceSelects();
document.addEventListener("visibilitychange", () => {
  if (document.visibilityState === "visible") refresh();
});

showView(recall("qsick.manager.view") || "home");
loadAnnouncement();
refresh();
setInterval(refresh, 2500);
