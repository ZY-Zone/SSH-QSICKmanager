/* 安装向导（小窗口）：四步检查、下载源、进度、缺失警告。
 *
 * 与主界面共用 Launcher 服务；向导只负责"把环境弄齐"，完成之后调 UI.Finish()
 * 关掉自己、显示主窗口。 */
"use strict";

const call = (name, ...args) => window.mygo.call(name, ...args);
const el = (id) => document.getElementById(id);
const ORDER = ["uv", "python", "screen", "qsick", "runtime", "update", "deps"];

const state = {
  info: null,
  steps: [],
  busy: false,
  currentFix: "",
  warned: false,
  pickingDir: false,
  // shownError：已经弹过窗的错误，别每次轮询都再弹一遍。
  shownError: "",
  // 流程推进：revealed = 已经走完的步骤数；active = 正在"检查"的那一步。
  // 每一格至少停留 1 秒，否则一打开六个节点全绿，看不出顺序。
  revealed: 0,
  active: null,
  activeAt: 0,
};

const STEP_MIN_MS = 300;

// 第一道门：没有服务器配置或连不上时，先显示连接表单；连接成功后才启动
// 原来的环境检查流程。serverReady 防止 400ms 轮询在连接前访问远程。
let serverReady = false;
let serverTimer = null;
const explorer = { kind: "parent", path: "", parent: "" };

function escapeHtml(value) {
  return String(value == null ? "" : value)
    .replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
}

// blocking 判断这一步是否需要用户先处理（失败、缺前置、或有可操作项）。
function blocking(step) {
  if (!step) return false;
  if (step.state === "fail" || step.state === "pending") return true;
  if (step.state === "warn" && step.fix) return true;
  return false;
}

// displayedSteps 把后端结果按"逐项推进"的进度渲染出来。
//
//   index < revealed            → 已经出结论，显示真实状态
//   index === revealed, active   → 正在检查（转圈）
//   index === revealed, 无 active → 停在这里等用户（失败/待处理），显示真实状态
//   index > revealed            → 未开始
function displayedSteps(real) {
  const byKey = Object.fromEntries(real.map((step) => [step.key, step]));
  return ORDER.map((key, index) => {
    const step = byKey[key] || { key, label: key, state: "pending", detail: "" };
    if (index < state.revealed) return step;
    if (state.active === index) {
      return { ...step, state: "checking", detail: "检查中…", fix: "" };
    }
    if (index === state.revealed && state.active === null) {
      // 下一步还没轮到：需要用户处理的（失败/待处理）直接显示真实状态；
      // 其余先画成"检查中"——否则会先闪一个 ✓，再退回转圈。
      return blocking(step) ? step : { ...step, state: "checking", detail: "检查中…", fix: "" };
    }
    return { ...step, state: "pending", detail: "等待上一步", fix: "" };
  });
}

function renderSteps(real) {
  const steps = displayedSteps(real);
  const byKey = Object.fromEntries(steps.map((step) => [step.key, step]));
  const failing = steps.find((step) => step.state === "fail") ||
    steps.find((step) => step.state === "warn" && step.fix);
  el("steps").classList.toggle("raised", Boolean(failing));
  el("steps").innerHTML = ORDER.map((key, index) => {
    const step = byKey[key] || { label: key, state: "pending", detail: "" };
    const mark = step.state === "ok" ? "✓"
      : step.state === "fail" ? "!"
      : step.state === "checking" ? "…"
      : step.state === "warn" ? "…"
      : String(index + 1);
    return `<div class="step" data-state="${step.state}" title="${escapeHtml(step.detail)}">
        <div class="node">${mark}</div>
        <div class="label">${escapeHtml(step.label)}</div>
        <div class="detail">${escapeHtml(step.detail || "")}</div>
      </div>`;
  }).join("");

  const allRevealed = state.revealed >= ORDER.length;
  // soft 的步骤（更新检查还没结论/离线）不挡"进入启动器"。
  const done = allRevealed && real.every((step) => step.state === "ok" || step.soft);
  el("btn-done").hidden = !done;

  if (failing) {
    showFix(failing);
  } else {
    el("fix-panel").hidden = true;
  }
  renderFlowProgress(done);
}

// renderFlowProgress 在没有后台任务时，用"流程进度"填进度条。
function renderFlowProgress(done) {
  if (state.progress && state.progress.running) return;
  const total = ORDER.length;
  const ratio = (state.revealed + (state.active !== null ? 0.5 : 0)) / total;
  const percent = Math.max(0, Math.min(100, Math.round(ratio * 100)));
  el("progress-bar").style.width = percent + "%";
  el("progress-percent").textContent = percent + "%";
  const current = state.active !== null ? ORDER[state.active] : null;
  if (done) {
    el("progress-label").textContent = "环境就绪";
  } else if (current) {
    const label = (state.steps.find((step) => step.key === current) || {}).label || current;
    el("progress-label").textContent = "检查中：" + label;
  } else {
    el("progress-label").textContent = "已检查 " + state.revealed + " / " + total;
  }
}

// pump 推进一步：给每一步至少 STEP_MIN_MS 的"检查中"，然后把结论亮出来。
function pump() {
  if (state.progress && state.progress.running) return;
  if (state.revealed >= ORDER.length) return;
  const step = state.steps.find((item) => item.key === ORDER[state.revealed]);

  if (state.active === null) {
    if (!step || blocking(step)) return; // 需要用户处理：停在这一步
    state.active = state.revealed;
    state.activeAt = Date.now();
    return;
  }

  if (Date.now() - state.activeAt < STEP_MIN_MS) return;
  if (!step) { state.active = null; return; }
  // 真正需要用户做决定的（失败、待处理、有新版本）停在原地，把面板展开。
  if (blocking(step) || (step.state === "warn" && !step.soft)) {
    state.active = null;
    return;
  }
  if (step.state === "ok") {
    state.revealed += 1;
    state.active = null;
    return;
  }
  // soft 的 warn（检查中 / 待检查但没 fix）继续等下一轮。
  if (step.state === "warn" && step.soft) return;
  state.active = null;
}

const SOURCES = {
  python: [["uv", "uv 自动下载 CPython 3.12"]],
  screen: [["install", "安装 screen（持久运行 QSICK）"]],
  uv: [["tsinghua", "清华镜像（默认）"], ["aliyun", "阿里云镜像"], ["ustc", "中科大镜像"], ["none", "不使用镜像"]],
  qsick: [["github", "GitHub 直连（git clone / ZIP）"], ["gh-v4", "gh-proxy v4（git clone / ZIP）"], ["gh-v6", "gh-proxy v6（git clone / ZIP）"], ["gh-main", "gh-proxy 主站（git clone / ZIP）"]],
  runtime: [["gh-v4", "gh-proxy v4（默认）"], ["gh-v6", "gh-proxy v6"], ["gh-main", "gh-proxy 主站"], ["github", "GitHub 直连"], ["server", "项目服务器"]],
  deps: [["tsinghua", "清华镜像（默认）"], ["aliyun", "阿里云镜像"], ["ustc", "中科大镜像"], ["none", "不使用镜像"]],
  update: [["github", "GitHub 直连（git pull）"], ["gh-v4", "gh-proxy v4（git pull）"], ["gh-v6", "gh-proxy v6（git pull）"], ["gh-main", "gh-proxy 主站（git pull）"]],
};

const FIX_LABELS = {
  qsick: "获取源码并安装",
  runtime: "开始下载",
  update: "更新 QSICK",
  uv: "开始安装",
  deps: "同步依赖",
  python: "用 uv 安装 Python",
  screen: "安装 screen",
};

// currentSettings 返回当前设置（保留用户已经选好的其它源，只改当前这一步的）。
function currentSettings(overrides = {}) {
  const settings = (state.info && state.info.settings) || {};
  return {
    install_dir: "",
    qsick_source: settings.qsick_source || "github",
    runtime_source: settings.runtime_source || "gh-v4",
    uv_mirror: settings.uv_mirror || "tsinghua",
    // 后端是整体替换：这几项必须原样带上，否则向导里保存一次下载源就会把它们清零。
    theme: settings.theme || "system",
    download_dir: settings.download_dir || "",
    skip_update_check: Boolean(settings.skip_update_check),
    start_with_windows: Boolean(settings.start_with_windows),
    auto_start_qsick: Boolean(settings.auto_start_qsick),
    // 没选过时保持空串；后端会保持"未知"并省略写盘，绝不默认成 normal。
    startup_mode: settings.startup_mode || "",
    ...overrides,
  };
}

function showFix(step) {
  if (state.busy) return;
  // 有任务在跑：面板让位给进度条，别在下载/解包过程中一直冒出来。
  if (state.progress && state.progress.running) {
    el("fix-panel").hidden = true;
    return;
  }
  const key = step.fix || step.key;
  const panel = el("fix-panel");
  const select = el("fix-source");
  panel.hidden = false;
  el("fix-title").textContent = step.label + "：" + step.detail;

  // 更新这一步的按钮文案取决于"查没查到新版本"，而它会在轮询中从"待检查"变成
  // "有新版本"。所以必须在下面那个"同一步骤早退"之前更新，否则按钮一直停在
  // 「开始检查」，点下去却是更新。
  if (key === "update") {
    const hasUpdate = step.detail.includes("有新版本");
    el("btn-fix").textContent = hasUpdate ? "开始更新" : "开始检查";
    el("fix-hint").textContent = hasUpdate
      ? "可以更新到最新源码，也可以跳过这次"
      : "先检查一下有没有新版本，也可以跳过";
  }

  // 同一步骤的轮询不要重建下拉：重建会把用户刚选的下载源冲掉，看起来就是
  // "选了一下又自动跳回默认值"。
  if (state.currentFix === key && select.options.length > 0) {
    return;
  }
  state.currentFix = key;
  select.innerHTML = (SOURCES[key] || [["none", "不处理"]])
    .map(([value, label]) => `<option value="${value}">${label}</option>`).join("");
  refreshSelect(select);
  // 下载源是"下载前"选的：把当前设置作为初始选中项，但之后由用户决定。
  const settings = (state.info && state.info.settings) || {};
  const preset = {
    qsick: settings.qsick_source,
    update: settings.qsick_source,
    runtime: settings.runtime_source,
    uv: settings.uv_mirror,
    deps: settings.uv_mirror,
  }[key];
  if (preset && [...select.options].some((option) => option.value === preset)) {
    select.value = preset;
  }
  refreshSelect(select);
  // QQ 客户端是必需项：没有 runtime 起不了 QSICK，"跳过"在这里只会误导。
  // Python 也必须由 uv 安装，不能跳过成系统 Python。
  el("btn-skip").hidden = key === "runtime" || key === "qsick" || key === "deps" || key === "python";
  el("btn-skip").textContent = key === "update" ? "跳过更新" : "跳过";
  // 已有安装包只对 QQ 客户端有意义；已有 QSICK 目录只对 QSICK 这一步有意义。
  // SSH 版没有本地安装包；运行时统一在服务器上由 QSICK 多线程下载器完成。
  el("btn-file").hidden = true;
  el("btn-dir-qsick").hidden = key !== "qsick";
  // 更新检查不需要选下载源（更新走仓库自己的 remote）；Python 由 uv 自动选择版本。
  el("fix-source").hidden = key === "update" || key === "python";
  const sourceWrap = el("fix-source").closest(".select");
  if (sourceWrap) sourceWrap.hidden = key === "update" || key === "python";

  if (key === "update") {
    // 下拉与其余控件在 update 这一步都隐藏，文案已按最新状态设好。
    return;
  }
  el("btn-fix").textContent = FIX_LABELS[key] || "开始";
  el("fix-hint").textContent = key === "update"
    ? "有新版本可以更新，也可以跳过这次"
    : key === "python"
      ? "uv 会下载并安装 CPython 3.14.6；不使用系统 Python"
      : "选好下载源后点「开始下载」";
}

async function fix() {
  const source = el("fix-source").value;
  const updateStep = state.steps.find((step) => step.key === "update");
  const updating = state.currentFix === "update" && updateStep && updateStep.detail.includes("有新版本");
  state.busy = true;
  // 点"开始"之后这块内容就该让位给进度条；失败/有新版本时下一轮轮询会再展开。
  el("fix-panel").hidden = true;
  try {
    if (source === "skip") {
      // 跳过：用户自己装 Python，向导不再挡路，但仍然显示未就绪。
      el("fix-panel").hidden = true;
      return;
    }
    if (state.currentFix === "qsick") {
      // 克隆需要一个落地目录：到这里才问，取消就什么都不做。
      if (!(state.info && state.info.install_dir)) {
        const dir = await call("Launcher.ChooseDir");
        if (!dir) return;
        state.pickingDir = false;
        state.warned = false;
        log("安装目录：" + dir);
      }
      await call("Launcher.SaveSettings", currentSettings({ qsick_source: source }));
      await call("Launcher.InstallQSICK");
    } else if (state.currentFix === "update") {
      if (updating) {
        // 更新就是重跑安装流程：fetch + reset 到 origin/main，再 uv sync。
        // 更新没有下载源可选：把当前设置原样带回，别把 gh-v* 误改成 github。
        await call("Launcher.SaveSettings", currentSettings({}));
        await call("Launcher.InstallQSICK");
      } else {
        await call("Launcher.CheckUpdate");
      }
    } else if (state.currentFix === "runtime") {
      // 运行时下载是整条流程最慢的一步：进度条会走 10%–95%，其余留给解包。
      await call("Launcher.SaveSettings", currentSettings({ runtime_source: source }));
      await call("Launcher.FetchRuntime");
    } else if (state.currentFix === "uv") {
      await call("Launcher.SaveSettings", currentSettings({ uv_mirror: source }));
      await call("Launcher.InstallUV");
    } else if (state.currentFix === "deps") {
      await call("Launcher.SaveSettings", currentSettings({ uv_mirror: source }));
      await call("Launcher.SyncDeps");
    } else if (state.currentFix === "python") {
      await call("Launcher.InstallPython");
    } else if (state.currentFix === "screen") {
      await call("Launcher.InstallScreen");
    }
  } catch (error) {
    log("操作失败：" + describe(error));
  } finally {
    state.busy = false;
  }
}

// chooseExistingQSICK 直接指定一份已有的 QSICK 源码目录。
async function chooseExistingQSICK() {
  openExplorer("qsick", "");
}

// useExistingInstaller 选一个本地 QQNT 安装包：先校验 sha256，通过后直接解压。
async function useExistingInstaller() {
  try {
    const path = await call("Launcher.ChooseRuntimeInstaller");
    if (!path) return;
    log("校验已有安装包：" + path);
    await call("Launcher.UseRuntimeInstaller", path);
  } catch (error) {
    showModal("无法使用该安装包", describe(error), [{ label: "知道了", kind: "primary" }]);
  }
}

function describe(error) {
  return (error && (error.message || error.error)) || String(error);
}

function log(line) {
  console.log(line);
  el("wizard-hint").textContent = line;
}

function renderProgress(progress) {
  // 没有后台任务时进度条归流程管（renderFlowProgress 已画好），别用后端空进度覆盖它。
  if (!progress.running && !progress.error && !progress.label) return;
  const percent = Math.round((progress.total || 0) * 100);
  el("progress-bar").style.width = percent + "%";
  el("progress-percent").textContent = percent + "%";
  el("progress-label").textContent = progress.error
    ? "失败：" + progress.error
    : (progress.detail ? `${progress.label} · ${progress.detail}` : progress.label || "就绪");
  el("btn-fix").disabled = Boolean(progress.running);
  el("btn-file").disabled = Boolean(progress.running);
  // 版本不对这类错误要"提醒"，不能只躺在进度条那行小字里。
  if (progress.error && progress.error !== state.shownError) {
    state.shownError = progress.error;
    showModal("处理失败", progress.error, [{ label: "知道了", kind: "primary" }]);
  }
}

function showModal(title, body, actions) {
  el("modal-title").textContent = title;
  el("modal-body").textContent = body || "";
  el("modal-actions").innerHTML = "";
  for (const action of actions) {
    const button = document.createElement("button");
    button.className = "btn " + (action.kind || "");
    button.textContent = action.label;
    button.onclick = () => { el("modal").hidden = true; action.onClick && action.onClick(); };
    el("modal-actions").appendChild(button);
  }
  el("modal").hidden = false;
}

// 启动模式：首次启动（配置里没有 startup_mode 键）时必须先二选一，
// 而且在用户选好之前不能发起第一次 Launcher.Check。
let startupPromptOpen = false;

function promptStartupMode() {
  if (startupPromptOpen) return;
  startupPromptOpen = true;
  showModal("选择启动模式", "请选择 QSICK 的启动模式：常规模式使用 QQ 客户端；签名模式不依赖 QQ 客户端，启动时会向 QSICK 传递 --signature 参数。之后可在启动器设置里更改。", [
    { label: "常规模式", onClick: () => chooseStartupMode("normal") },
    { label: "签名模式", kind: "primary", onClick: () => chooseStartupMode("signature") },
  ]);
}

async function chooseStartupMode(mode) {
  try {
    await call("Launcher.SetStartupMode", mode);
    startupPromptOpen = false;
    log("启动模式：" + (mode === "signature" ? "签名模式" : "常规模式"));
    await refresh();
  } catch (error) {
    showModal("保存启动模式失败", describe(error), [
      { label: "重试", kind: "primary", onClick: () => chooseStartupMode(mode) },
    ]);
  }
}

// checkUpdate 只在向导打开时查一次远端：每次轮询都打 GitHub API 既慢又限流。
async function refresh() {
  if (!serverReady) return;
  try {
    const info = await call("Launcher.Info");
    state.info = info;
    // 向导也跟随同一个主题设置。
    const root = document.documentElement;
    if (info.settings.theme === "light" || info.settings.theme === "dark") {
      root.dataset.theme = info.settings.theme;
    } else {
      delete root.dataset.theme;
    }
    el("logo").src = "icon.png";
    el("dir-text").textContent = info.install_dir || "尚未选择安装目录";
    el("dir-text").title = info.install_dir || "";
    // 首次启动：先让用户选启动模式并立即保存，然后才做第一次环境检查。
    if (info.startup_mode_missing) {
      promptStartupMode();
      return;
    }
    // 主界面已经选好模式时，关掉这里可能残留的模式提示。
    if (startupPromptOpen && el("modal-title").textContent === "选择启动模式") {
      el("modal").hidden = true;
    }
    startupPromptOpen = false;
    state.steps = await call("Launcher.Check");
    state.progress = await call("Launcher.Progress");
    pump();
    renderSteps(state.steps);
    renderProgress(state.progress);
    if (!info.qsick.installed && !state.warned) {
      state.warned = true;
      showModal("还没有 QSICK", "需要先拉取一份 QSICK 才能继续。确认后会停在 QSICK 这一步，按提示选目录或使用已有目录。", [
        {
          label: "确认",
          kind: "primary",
          // 只把面板展开：目录选择延后到真正点「克隆源码并安装」时，
          // 因为旁边还有「选择已有 QSICK 目录…」，先弹目录框就把选择架住了。
          onClick: () => showFix({ label: "QSICK", detail: "未安装", fix: "qsick" }),
        },
        { label: "退出启动器", kind: "ghost", onClick: () => call("UI.Quit") },
      ]);
    }
  } catch (error) {
    log("读取状态失败：" + describe(error));
  }
}

function showServerError(message) {
  if (el("server-error")) el("server-error").textContent = message || "";
}

function applyServerState(state) {
  const auth = el("server-auth");
  if (auth && state.auth) auth.value = state.auth;
  if (el("server-host")) el("server-host").value = state.host || "";
  if (el("server-user")) el("server-user").value = state.user || "";
  if (el("server-key")) el("server-key").value = state.key_path || "";
  if (el("server-remember")) el("server-remember").checked = Boolean(state.remember);
  if (el("server-password")) el("server-password").value = "";
  showServerError(state.error || "");
  syncServerAuth();
}

function syncServerAuth() {
  const key = el("server-auth") && el("server-auth").value === "key";
  if (el("server-password-row")) el("server-password-row").hidden = key;
  if (el("server-key-row")) el("server-key-row").hidden = !key;
}

function enterWizard() {
  serverReady = true;
  if (el("server-gate")) el("server-gate").hidden = true;
  if (el("wizard-content")) el("wizard-content").hidden = false;
  refresh();
  if (!serverTimer) serverTimer = setInterval(refresh, 400);
}

async function initServerGate() {
  if (el("server-gate")) el("server-gate").hidden = false;
  if (el("wizard-content")) el("wizard-content").hidden = true;
  try {
    const state = await call("Launcher.ServerState");
    applyServerState(state || {});
    if (state && state.connected) enterWizard();
  } catch (error) {
    showServerError(describe(error));
  }
}

async function connectServer() {
  const button = el("server-connect");
  if (button) button.disabled = true;
  showServerError("");
  const input = {
    host: el("server-host") ? el("server-host").value.trim() : "",
    port: 22,
    user: el("server-user") ? el("server-user").value.trim() : "",
    auth: el("server-auth") ? el("server-auth").value : "password",
    key_path: el("server-key") ? el("server-key").value.trim() : "",
    password: el("server-password") ? el("server-password").value : "",
    remember: el("server-remember") ? el("server-remember").checked : false,
  };
  if (!input.host || !input.user) {
    showServerError("请填写用户名和服务器地址");
    if (button) button.disabled = false;
    return;
  }
  try {
    await call("Launcher.ConnectServer", input);
    const state = await call("Launcher.ServerState");
    applyServerState(state || {});
    if (state && state.connected) enterWizard();
    else showServerError((state && state.error) || "连接失败");
  } catch (error) {
    showServerError(describe(error));
  } finally {
    if (button) button.disabled = false;
  }
}

function chooseServerKey() {
  call("Launcher.ChooseKeyFile").then(function (path) {
    if (path && el("server-key")) el("server-key").value = path;
  }).catch(function (error) {
    showServerError(describe(error));
  });
}

function explorerError(message) {
  const node = el("ssh-explorer-error");
  if (node) node.textContent = message || "";
}

function renderExplorer(listing) {
  explorer.path = listing.path || "";
  explorer.parent = listing.parent || "";
  if (el("ssh-explorer-path")) el("ssh-explorer-path").value = explorer.path;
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
    row.dataset.path = item.path;
    row.innerHTML = '<span class="ico">▸</span><span class="name"></span>';
    row.querySelector(".name").textContent = item.name;
    row.onclick = function () { explorerLoad(item.path); };
    list.appendChild(row);
  });
}

async function explorerLoad(path) {
  explorerError("读取目录中…");
  try {
    const listing = await call("Launcher.RemoteDirs", path || "");
    explorerError("");
    renderExplorer(listing || {});
  } catch (error) {
    explorerError(describe(error));
  }
}

function openExplorer(kind, start) {
  explorer.kind = kind;
  if (el("ssh-explorer-title")) {
    el("ssh-explorer-title").textContent = kind === "qsick"
      ? "选择已有 QSICK 目录"
      : "选择部署上级目录";
  }
  if (el("ssh-explorer")) el("ssh-explorer").hidden = false;
  const select = el("ssh-explorer-select");
  if (select) select.textContent = kind === "qsick" ? "使用此目录" : "选择此上级目录";
  explorerLoad(start || "");
}

function closeExplorer() {
  if (el("ssh-explorer")) el("ssh-explorer").hidden = true;
  explorerError("");
}

async function confirmExplorer() {
  const button = el("ssh-explorer-select");
  if (button) button.disabled = true;
  try {
    if (explorer.kind === "qsick") {
      await call("Launcher.UseExistingQSICKDir", explorer.path);
      log("使用已有 QSICK 目录：" + explorer.path);
    } else {
      await call("Launcher.SetParentDir", explorer.path);
      log("部署上级目录：" + explorer.path);
    }
    closeExplorer();
    state.warned = false;
    await refresh();
  } catch (error) {
    explorerError(describe(error));
  } finally {
    if (button) button.disabled = false;
  }
}

async function chooseDir() {
  openExplorer("parent", "");
}

async function skipCurrentStep() {
  if (state.currentFix === "update") {
    // "可跳过"是流程的一部分：跳过之后这一步记为 ok，主窗口才能打开。
    await call("Launcher.SkipUpdate");
    log("已跳过这次更新");
    el("fix-panel").hidden = true;
    await refresh();
    return;
  }
  el("fix-panel").hidden = true;
}

// 自绘标题栏：向导只有最小化与关闭；关闭 = 退出启动器（main.go 的 OnClosed）
const win = window.mygo.window;
el("win-min").onclick = () => win.minimize();
el("win-close").onclick = () => win.close();
el("btn-done").onclick = () => call("UI.Finish");
el("btn-dir").onclick = chooseDir;
if (el("ssh-explorer-close")) el("ssh-explorer-close").onclick = closeExplorer;
if (el("ssh-explorer-cancel")) el("ssh-explorer-cancel").onclick = closeExplorer;
if (el("ssh-explorer-select")) el("ssh-explorer-select").onclick = confirmExplorer;
if (el("ssh-explorer-up")) el("ssh-explorer-up").onclick = function () {
  if (explorer.parent && explorer.parent !== explorer.path) explorerLoad(explorer.parent);
};
if (el("ssh-explorer-go")) el("ssh-explorer-go").onclick = function () {
  explorerLoad(el("ssh-explorer-path") ? el("ssh-explorer-path").value.trim() : "");
};
if (el("ssh-explorer-path")) el("ssh-explorer-path").onkeydown = function (event) {
  if (event.key === "Enter") explorerLoad(this.value.trim());
};
if (el("ssh-explorer")) el("ssh-explorer").onclick = function (event) {
  if (event.target === el("ssh-explorer")) closeExplorer();
};
el("btn-fix").onclick = fix;
el("btn-file").onclick = useExistingInstaller;
el("btn-dir-qsick").onclick = chooseExistingQSICK;
el("btn-skip").onclick = skipCurrentStep;
el("modal").onclick = (event) => {
  if (event.target !== el("modal")) return;
  // 启动模式必须二选一，点遮罩不能把提示关掉。
  const title = el("modal-title").textContent;
  if (title === "选择启动模式" || title === "保存启动模式失败") return;
  el("modal").hidden = true;
};

enhanceSelects();
if (el("server-auth")) el("server-auth").onchange = syncServerAuth;
if (el("server-key-pick")) el("server-key-pick").onclick = chooseServerKey;
if (el("server-connect")) el("server-connect").onclick = connectServer;
initServerGate();
