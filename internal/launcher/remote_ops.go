package launcher

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	pathpkg "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const serverRepoURL = "https://github.com/ZY-Zone/QSICK--QQ_NT-Bridge.git"
const serverArchiveURL = "https://github.com/ZY-Zone/QSICK--QQ_NT-Bridge/archive/refs/heads/main.tar.gz"

// ErrStartupModeRequired means the user has not chosen a startup mode yet.
var ErrStartupModeRequired = errors.New("请先选择启动模式（常规模式或签名模式）")

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (l *Launcher) background(step string, job func(context.Context) error) {
	l.mu.Lock()
	l.progress.set(step, "准备中", "", 0, 0, true)
	l.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := job(ctx); err != nil {
			l.progress.logf("失败：%v", err)
			l.progress.setError(step, err)
			return
		}
		// The setup wizard polls Check immediately after a job; do not let the
		// two-second check cache report the state from before this operation.
		l.checkMu.Lock()
		l.checkAt = time.Time{}
		l.checkMu.Unlock()
		l.updateMu.Lock()
		l.updateAt = time.Time{}
		l.updateMu.Unlock()
	}()
}

func (l *Launcher) streamRemote(ctx context.Context, step, script string, parse func(string) (string, float64, bool)) error {
	if err := l.ensureConnected(ctx); err != nil {
		return err
	}
	l.mu.Lock()
	remote := l.remote
	l.mu.Unlock()
	if remote == nil {
		return errors.New("SSH 连接已断开")
	}
	progress := 0.03
	lastLabel := "执行中"
	lastDetail := "等待服务器输出…"
	var progressMu sync.Mutex
	done := make(chan struct{})
	var tickerWG sync.WaitGroup
	tickerWG.Add(1)
	go func() {
		defer tickerWG.Done()
		ticker := time.NewTicker(900 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				progressMu.Lock()
				progress = math.Min(0.92, progress+0.006)
				item := progress
				label := lastLabel
				progressMu.Unlock()
				l.progress.set(step, label, lastDetail, item, 1, true)
			}
		}
	}()
	err := remote.Stream(ctx, script, func(line string) {
		line = strings.TrimSpace(line)
		if line == "" {
			return
		}
		l.progress.logf("%s", line)
		label := "执行中"
		detail := line
		if strings.HasPrefix(detail, "QSICK_PROGRESS ") {
			detail = strings.TrimSpace(strings.TrimPrefix(detail, "QSICK_PROGRESS "))
		} else if strings.HasPrefix(detail, "QSICK_TOTAL ") {
			detail = "已连接下载源"
		}
		progressMu.Lock()
		item := progress
		if parse != nil {
			if parsedLabel, parsedItem, ok := parse(line); ok {
				label = parsedLabel
				if parsedItem >= 0 {
					item = parsedItem
					progress = math.Max(progress, parsedItem)
				}
			}
		}
		progress = math.Min(0.92, progress+0.012)
		lastLabel = label
		lastDetail = detail
		progressMu.Unlock()
		l.progress.set(step, label, detail, item, 1, true)
	})
	close(done)
	tickerWG.Wait()
	return err
}

func linuxRuntimeProgress(line string, total *float64) (string, float64, bool) {
	if strings.HasPrefix(line, "QSICK_TOTAL ") {
		value, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "QSICK_TOTAL ")), 64)
		if err == nil && value > 0 {
			*total = value
			return "准备下载 LinuxQQ", 0.04, true
		}
		return "准备下载 LinuxQQ", -1, true
	}
	if strings.HasPrefix(line, "QSICK_PROGRESS ") {
		message := strings.TrimSpace(strings.TrimPrefix(line, "QSICK_PROGRESS "))
		if *total > 0 {
			fields := strings.Fields(message)
			for index, field := range fields {
				valueText := ""
				if field == "MB" && index > 0 {
					valueText = fields[index-1]
				} else if strings.HasSuffix(field, "MB") {
					valueText = strings.TrimSuffix(field, "MB")
				}
				if valueText != "" {
					value, err := strconv.ParseFloat(valueText, 64)
					if err == nil && value >= 0 {
						return "下载 LinuxQQ", math.Min(0.90, 0.05+0.85*(value*1024*1024 / *total)), true
					}
				}
			}
		}
		return "下载 LinuxQQ", -1, true
	}
	return "", 0, false
}

func (l *Launcher) uvIndexURL() string {
	l.mu.Lock()
	mirror := strings.TrimSpace(strings.ToLower(l.settings.UVMirror))
	l.mu.Unlock()
	switch mirror {
	case "tsinghua":
		return "https://pypi.tuna.tsinghua.edu.cn/simple"
	case "aliyun":
		return "https://mirrors.aliyun.com/pypi/simple"
	case "ustc":
		return "https://pypi.mirrors.ustc.edu.cn/simple"
	default:
		return ""
	}
}

func uvIndexEnv(index string) string {
	if index == "" {
		return ""
	}
	return "UV_DEFAULT_INDEX=" + shellQuote(index) + " "
}

func (l *Launcher) InstallUV() string {
	l.background("uv", func(ctx context.Context) error {
		l.progress.logf("在服务器上安装 uv")
		script := `export PATH="$HOME/.local/bin:$PATH"
if ! command -v curl >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apt-get update && apt-get install -y curl; else sudo -n apt-get update && sudo -n apt-get install -y curl; fi
  elif command -v dnf >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then dnf install -y curl; else sudo -n dnf install -y curl; fi
  elif command -v pacman >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then pacman -Sy --noconfirm curl; else sudo -n pacman -Sy --noconfirm curl; fi
  elif command -v zypper >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then zypper --non-interactive install curl; else sudo -n zypper --non-interactive install curl; fi
  elif command -v apk >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apk add curl; else sudo -n apk add curl; fi
  else
    echo "curl is missing and this distribution is not supported automatically" >&2
    exit 1
  fi
fi
curl -LsSf https://astral.sh/uv/install.sh | sh`
		if err := l.streamRemote(ctx, "uv", script, nil); err != nil {
			return err
		}
		l.progress.finish("服务器上的 uv 已安装")
		return nil
	})
	return "started"
}

func (l *Launcher) InstallScreen() string {
	l.background("screen", func(ctx context.Context) error {
		script := `if command -v screen >/dev/null 2>&1; then screen --version; exit 0; fi
if command -v apt-get >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then apt-get update && apt-get install -y screen; else sudo -n apt-get update && sudo -n apt-get install -y screen; fi
elif command -v dnf >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then dnf install -y screen; else sudo -n dnf install -y screen; fi
elif command -v yum >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then yum install -y screen; else sudo -n yum install -y screen; fi
elif command -v pacman >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then pacman -Sy --noconfirm screen; else sudo -n pacman -Sy --noconfirm screen; fi
elif command -v zypper >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then zypper --non-interactive install screen; else sudo -n zypper --non-interactive install screen; fi
elif command -v apk >/dev/null 2>&1; then
  if [ "$(id -u)" -eq 0 ]; then apk add screen; else sudo -n apk add screen; fi
else
  echo "screen is missing and this distribution is not supported automatically" >&2
  exit 1
fi`
		if err := l.streamRemote(ctx, "screen", script, nil); err != nil {
			return err
		}
		l.progress.finish("服务器上的 screen 已安装")
		return nil
	})
	return "started"
}

func (l *Launcher) InstallPython() string {
	l.background("python", func(ctx context.Context) error {
		script := `export PATH="$HOME/.local/bin:$PATH"
if ! command -v uv >/dev/null 2>&1; then echo "uv is not installed" >&2; exit 1; fi
uv python install 3.12`
		if err := l.streamRemote(ctx, "python", script, nil); err != nil {
			return err
		}
		l.progress.finish("服务器上的 Python 已准备")
		return nil
	})
	return "started"
}

func (l *Launcher) InstallQSICK() string {
	l.background("qsick", func(ctx context.Context) error {
		l.mu.Lock()
		dir := l.settings.InstallDir
		l.mu.Unlock()
		if dir == "" {
			return errorsNew("服务器安装目录为空，请重新连接服务器")
		}
		// Updating source or sync dependencies while QSICK is running can leave
		// the remote process on old files. An update/install is explicit, so
		// stop the manager-owned screen session first.
		if err := l.stopRemote(false); err != nil {
			l.progress.logf("停止旧 QSICK 失败，继续更新：%v", err)
		}
		l.invalidateRunStatus()
		script := remoteInstallScript(dir, uvIndexEnv(l.uvIndexURL()), l.startupMode())
		if err := l.streamRemote(ctx, "qsick", script, nil); err != nil {
			return err
		}
		l.progress.finish("服务器上的 QSICK 已安装")
		return nil
	})
	return "started"
}

// remoteInstallScript builds the remote install/update script. Signature mode
// omits the LinuxQQ helper definitions and the GTK/NSS/X11 dependency install;
// everything else (source checkout and uv sync) is unchanged.
func remoteInstallScript(dir, uvEnv, startupMode string) string {
	q := shellQuote(dir)
	repo := shellQuote(serverRepoURL)
	return fmt.Sprintf(linuxQQDepsPrelude(startupMode)+`set -e
mkdir -p %s
command -v git >/dev/null 2>&1 || {
  if command -v apt-get >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apt-get update && apt-get install -y git; else sudo -n apt-get update && sudo -n apt-get install -y git; fi
  elif command -v dnf >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then dnf install -y git; else sudo -n dnf install -y git; fi
  elif command -v pacman >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then pacman -Sy --noconfirm git; else sudo -n pacman -Sy --noconfirm git; fi
  elif command -v zypper >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then zypper --non-interactive install git; else sudo -n zypper --non-interactive install git; fi
  elif command -v apk >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apk add git; else sudo -n apk add git; fi
  else
    echo "git is missing and this distribution is not supported automatically" >&2
    exit 1
  fi
}
if ! command -v node >/dev/null 2>&1 || ! command -v Xvfb >/dev/null 2>&1; then
  if command -v apt-get >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apt-get install -y nodejs npm xvfb ffmpeg dpkg binutils tar xz-utils screen; else sudo -n apt-get install -y nodejs npm xvfb ffmpeg dpkg binutils tar xz-utils screen; fi
  elif command -v dnf >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then dnf install -y nodejs npm xorg-x11-server-Xvfb ffmpeg dpkg binutils tar xz screen; else sudo -n dnf install -y nodejs npm xorg-x11-server-Xvfb ffmpeg dpkg binutils tar xz screen; fi
  elif command -v pacman >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then pacman -Sy --noconfirm nodejs npm xorg-server-xvfb ffmpeg dpkg binutils tar xz screen; else sudo -n pacman -Sy --noconfirm nodejs npm xorg-server-xvfb ffmpeg dpkg binutils tar xz screen; fi
  elif command -v zypper >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then zypper --non-interactive install nodejs npm xvfb ffmpeg dpkg binutils tar xz screen; else sudo -n zypper --non-interactive install nodejs npm xvfb ffmpeg dpkg binutils tar xz screen; fi
  elif command -v apk >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then apk add nodejs npm xvfb ffmpeg dpkg binutils tar xz screen; else sudo -n apk add nodejs npm xvfb ffmpeg dpkg binutils tar xz screen; fi
  fi
fi
%sif [ -d %s/.git ]; then
  git -C %s remote set-url origin %s
  git -C %s fetch --depth 1 origin main
  git -C %s reset --hard origin/main
elif [ -f %s/pyproject.toml ]; then
  :
else
  git clone --depth 1 %s %s
fi
if [ -f %s/pyproject.toml ]; then
  cd %s
  export PATH="$HOME/.local/bin:$PATH"
  %suv sync
fi
`, q, linuxQQDepsInstallCall(startupMode), q, q, repo, q, q, q, repo, q, q, q, uvEnv)
}

func (l *Launcher) FetchRuntime() string {
	if l.signatureMode() {
		l.progress.logf("签名模式不依赖 LinuxQQ 客户端，已跳过运行时下载")
		return "skipped"
	}
	l.background("runtime", func(ctx context.Context) error {
		l.mu.Lock()
		dir := l.settings.InstallDir
		l.mu.Unlock()
		if dir == "" {
			return errorsNew("服务器安装目录为空")
		}
		q := shellQuote(dir)
		uvEnv := uvIndexEnv(l.uvIndexURL())
		// The download itself is QSICK's server-side six-thread downloader.
		// The manager only relays its progress lines over SSH.
		script := fmt.Sprintf(linuxQQDepsShell+`set -e
if qsick_linuxqq_libs_missing; then
  qsick_linuxqq_install_deps
fi
cd %s
export PATH="$HOME/.local/bin:$PATH"
if [ ! -x .venv/bin/python ]; then
  %suv sync
fi
if [ ! -x .venv/bin/python ]; then
  echo "服务器上的 .venv 未就绪，请先同步依赖" >&2
  exit 1
fi
PYTHONPATH="$PWD/src" .venv/bin/python - <<'PY'
import urllib.request
from pathlib import Path
from qsick import runtime_fetch

print("QSICK_PROGRESS 正在准备 QQNT 下载", flush=True)
try:
    request = urllib.request.Request(runtime_fetch.LINUX_DEB_URL, method="HEAD")
    with urllib.request.urlopen(request, timeout=20) as response:
        value = response.headers.get("Content-Length") or "0"
        print("QSICK_TOTAL " + str(value), flush=True)
except Exception:
    pass

def report(message):
    print("QSICK_PROGRESS " + str(message), flush=True)

runtime_fetch.set_progress_sink(report)
runtime_fetch.ensure_runtime(Path("headlessClient/Pipe"))
PY
`, q, uvEnv)
		var total float64
		err := l.streamRemote(ctx, "runtime", script, func(line string) (string, float64, bool) {
			return linuxRuntimeProgress(line, &total)
		})
		if err != nil {
			return err
		}
		l.progress.finish("服务器上的 LinuxQQ 客户端已准备")
		return nil
	})
	return "started"
}

func (l *Launcher) SyncDeps() string {
	l.background("deps", func(ctx context.Context) error {
		l.mu.Lock()
		dir := l.settings.InstallDir
		l.mu.Unlock()
		if dir == "" {
			return errorsNew("服务器安装目录为空")
		}
		q := shellQuote(dir)
		uvEnv := uvIndexEnv(l.uvIndexURL())
		script := fmt.Sprintf(`set -e
cd %s
export PATH="$HOME/.local/bin:$PATH"
%suv sync
`, q, uvEnv)
		if err := l.streamRemote(ctx, "deps", script, nil); err != nil {
			return err
		}
		l.progress.finish("服务器依赖已同步")
		return nil
	})
	return "started"
}

func errorsNew(text string) error { return fmt.Errorf("%s", text) }

// RemoteDirs is the directory browser used by the setup wizard. It runs
// `find` on the SSH server, so it works for any Linux distribution and does not
// depend on a native file picker on the Windows machine.
func (l *Launcher) RemoteDirs(dir string) (RemoteListing, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := l.ensureConnected(ctx); err != nil {
		return RemoteListing{}, err
	}
	target := strings.TrimSpace(dir)
	if target == "" || target == "~" || strings.HasPrefix(target, "~/") {
		l.mu.Lock()
		home := l.remote.Probe().Home
		l.mu.Unlock()
		if home == "" {
			home = "/"
		}
		if target == "" || target == "~" {
			target = home
		} else {
			target = pathpkg.Join(home, strings.TrimPrefix(target, "~/"))
		}
	}
	q := shellQuote(target)
	script := fmt.Sprintf(`cd %s 2>/dev/null || { echo "__QSICK_NO_DIR__"; exit 1; }
pwd
find . -mindepth 1 -maxdepth 1 -type d -print 2>/dev/null | sed 's#^./##' | sort
`, q)
	output, err := l.run(ctx, script)
	if err != nil {
		return RemoteListing{}, err
	}
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "__QSICK_NO_DIR__" {
		return RemoteListing{}, fmt.Errorf("目录不存在或无法访问：%s", target)
	}
	resolved := strings.TrimSpace(lines[0])
	if resolved == "" {
		return RemoteListing{}, fmt.Errorf("无法读取目录：%s", target)
	}
	listing := RemoteListing{Path: resolved, Parent: pathpkg.Dir(resolved)}
	seen := map[string]bool{}
	for _, line := range lines[1:] {
		name := strings.TrimSpace(line)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		listing.Dirs = append(listing.Dirs, RemoteDir{Name: name, Path: pathpkg.Join(resolved, name)})
	}
	sort.Slice(listing.Dirs, func(i, j int) bool { return listing.Dirs[i].Name < listing.Dirs[j].Name })
	return listing, nil
}

// SetParentDir is the "选择上级目录" action: QSICK itself goes into a fixed
// child named QSICK under the selected directory.
func (l *Launcher) SetParentDir(parent string) error {
	parent = strings.TrimSpace(parent)
	if parent == "" {
		return errors.New("请选择部署目录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := l.run(ctx, fmt.Sprintf("test -d %s && echo ok || echo missing", shellQuote(parent)))
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "ok" {
		return fmt.Errorf("服务器目录不存在：%s", parent)
	}
	return l.setRemoteInstallDir(pathpkg.Join(parent, remoteInstallName))
}

// UseExistingQSICKDir points the manager at an already deployed QSICK source
// tree. It only accepts a directory containing pyproject.toml and src/qsick.
func (l *Launcher) UseExistingQSICKDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return errors.New("请选择已有 QSICK 目录")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	script := fmt.Sprintf("test -f %s/pyproject.toml && test -d %s/src/qsick && echo ok || echo missing",
		shellQuote(dir), shellQuote(dir))
	out, err := l.run(ctx, script)
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "ok" {
		return fmt.Errorf("该目录不是 QSICK 源码目录（缺少 pyproject.toml 或 src/qsick）：%s", dir)
	}
	return l.setRemoteInstallDir(dir)
}

func (l *Launcher) setRemoteInstallDir(dir string) error {
	l.mu.Lock()
	l.settings.InstallDir = dir
	settings := l.settings
	l.mu.Unlock()
	if err := saveSettings(settings); err != nil {
		return err
	}
	l.checkMu.Lock()
	l.checkAt = time.Time{}
	l.checkSteps = nil
	l.checkMu.Unlock()
	l.ensureMu.Lock()
	l.configEnsured = false
	l.ensureMu.Unlock()
	l.configMu.Lock()
	l.configAt = time.Time{}
	l.configMu.Unlock()
	l.updateMu.Lock()
	l.updateAt = time.Time{}
	l.updateMu.Unlock()
	return nil
}

func (l *Launcher) WebUIURL() string {
	l.mu.Lock()
	host := strings.TrimSpace(l.settings.Server.Host)
	l.mu.Unlock()
	if host == "" {
		host = "127.0.0.1"
	}
	// If the connection form accepted host:port (SSH port), the WebUI host is
	// still only the host part; the WebUI port comes from qsick.json.
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	host = strings.Trim(host, "[]")
	return "http://" + net.JoinHostPort(host, strconv.Itoa(l.remoteWebUIPort())) + "/"
}

func (l *Launcher) WebUIEntryURL() string {
	base := strings.TrimRight(l.WebUIURL(), "/")
	login := base + "/login?next=/"
	client := &http.Client{Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(login)
	if err != nil {
		return login
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusFound, http.StatusSeeOther, http.StatusUnauthorized, http.StatusForbidden:
		return login
	default:
		return base + "/"
	}
}

func (l *Launcher) WebUIFramePolicy() FramePolicy {
	client := &http.Client{Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(l.WebUIEntryURL())
	if err != nil {
		return FramePolicy{}
	}
	defer response.Body.Close()
	if value := response.Header.Get("X-Frame-Options"); value != "" {
		return FramePolicy{Blocked: true, Reason: "X-Frame-Options: " + value}
	}
	csp := strings.ToLower(response.Header.Get("Content-Security-Policy"))
	if csp != "" && strings.Contains(csp, "frame-ancestors") &&
		!strings.Contains(csp, "127.0.0.1") && !strings.Contains(csp, "localhost") && !strings.Contains(csp, "*") {
		return FramePolicy{Blocked: true, Reason: "CSP frame-ancestors 不允许本机页面嵌入"}
	}
	return FramePolicy{}
}

func (l *Launcher) OpenWebUIInBrowser() error { return mygo.Shell.OpenExternal(l.WebUIEntryURL()) }
func (l *Launcher) OpenWebUI() string         { return l.WebUIURL() }
func (l *Launcher) WebUIPort() int            { return defaultWebUIPort }

func (l *Launcher) Start() (string, error) {
	// Re-read persisted settings on every start (including Restart) so the
	// selected mode is always honored, and never launch before it is known.
	mode := l.persistedStartupMode()
	if mode == "" {
		return "", ErrStartupModeRequired
	}
	l.mu.Lock()
	dir := l.settings.InstallDir
	l.mu.Unlock()
	if dir == "" {
		return "", errorsNew("还没有可用的服务器安装目录")
	}
	script := remoteStartScript(dir, mode)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	output, err := l.run(ctx, script)
	if err != nil {
		return "", err
	}
	l.mu.Lock()
	l.remotePID = 0
	l.startedAt = time.Now().Unix()
	l.mu.Unlock()
	l.invalidateRunStatus()
	if strings.Contains(output, "started") {
		l.progress.logf("已在服务器 screen 会话 qsick-manager 中启动 QSICK")
	} else {
		l.progress.logf("服务器上的 qsick-manager screen 会话已经存在")
	}
	return l.WebUIURL(), nil
}

// remoteQSICKStartCommand is the command run inside the persistent screen
// session. Normal mode keeps the exact existing command; signature mode only
// appends --signature.
func remoteQSICKStartCommand(startupMode string) string {
	command := `export PATH="$HOME/.local/bin:$PATH" && export PYTHONPATH="$PWD/src" && exec uv run --no-sync qsick`
	if startupMode == StartupModeSignature {
		command += " --signature"
	}
	return command
}

// remoteStartScript builds the remote start script. Signature mode skips the
// LinuxQQ runtime-library check/install and passes --signature to QSICK.
func remoteStartScript(dir, startupMode string) string {
	q := shellQuote(dir)
	// screen is deliberate: closing SSH-QSICKmanager must not terminate QSICK.
	// The session stays on the server after the SSH client (and the manager)
	// disappear, and the next manager can find it again.
	return fmt.Sprintf(linuxQQDepsPrelude(startupMode)+`set -e
cd %s
mkdir -p logs
if [ ! -x .venv/bin/python ]; then
  echo "服务器依赖尚未同步，请先在向导里完成依赖库同步" >&2
  exit 1
fi
if ! command -v screen >/dev/null 2>&1; then
  echo "screen is not installed; install it with the distribution package manager" >&2
  exit 1
fi
%sif screen -ls 2>/dev/null | grep -q '[.]qsick-manager'; then
  echo already
  exit 0
fi
export PATH="$HOME/.local/bin:$PATH"
chmod +x start.sh
screen -L -dmS qsick-manager sh -lc '%s'
echo started
`, q, linuxQQDepsInstallCall(startupMode), remoteQSICKStartCommand(startupMode))
}

func (l *Launcher) stopRemote(force bool) error {
	l.mu.Lock()
	dir := l.settings.InstallDir
	l.mu.Unlock()
	if dir == "" {
		return nil
	}
	q := shellQuote(dir)
	script := fmt.Sprintf(`cd %s || exit 0
screen -S qsick-manager -X quit 2>/dev/null || true
rm -f manager.pid
`, q)
	_, err := l.run(context.Background(), script)
	return err
}

func (l *Launcher) Stop() error {
	if err := l.stopRemote(false); err != nil {
		return err
	}
	l.mu.Lock()
	l.remotePID = 0
	l.mu.Unlock()
	l.invalidateRunStatus()
	return nil
}

// StopOwned intentionally does nothing. QSICK runs inside a remote screen
// session and must outlive this manager; the explicit "停止" button is the
// only thing allowed to quit that session.
func (l *Launcher) StopOwned() {}

func (l *Launcher) Restart() (string, error) {
	if err := l.Stop(); err != nil {
		return "", err
	}
	return l.Start()
}

func (l *Launcher) invalidateRunStatus() {
	l.runMu.Lock()
	l.runAt = time.Time{}
	l.runMu.Unlock()
}

func (l *Launcher) RunState() RunStatus {
	// The main window polls every 2.5 s. A slow SSH channel used to make two
	// overlapping screen checks race, which made the Start button flicker.
	// Keep one short-lived authoritative result and serialize the check.
	l.runMu.Lock()
	defer l.runMu.Unlock()
	if time.Since(l.runAt) < 2*time.Second {
		return l.runStatus
	}
	url := l.WebUIURL()
	l.mu.Lock()
	started := l.startedAt
	l.mu.Unlock()
	ours := false
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	output, err := l.run(ctx, `screen -ls 2>/dev/null | grep -q '[.]qsick-manager' && echo 1 || echo 0`)
	cancel()
	if err == nil && strings.TrimSpace(output) == "1" {
		ours = true
	}
	busy := webUIReachable(url)
	status := RunStatus{Ours: ours, External: busy && !ours, URL: url, StartedAt: started}
	status.Running = ours || busy
	switch {
	case ours && busy:
		status.Hint = "运行中（服务器 screen 会话 qsick-manager）"
	case ours:
		status.Hint = "启动中（screen 已运行，WebUI 尚未监听）"
	case status.External:
		status.Hint = "服务器 WebUI 已有实例在运行（不是本启动器启动的，无法从这里停止）"
	default:
		status.Hint = "未运行"
	}
	l.runAt = time.Now()
	l.runStatus = status
	return status
}

func (l *Launcher) Running() bool { return l.RunState().Running }

func webUIReachable(rawURL string) bool {
	// A plain TCP dial is not enough here: the local SSH forward listener accepts
	// every connection even when the remote WebUI is down, which would make
	// RunState claim an external instance is running. Ask HTTP through the
	// forward instead and give the remote side a short deadline.
	client := &http.Client{Timeout: 1200 * time.Millisecond}
	response, err := client.Get(rawURL)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode < 500
}
