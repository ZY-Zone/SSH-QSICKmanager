package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ZY-Zone/SSH-QSICK-Manager/internal/sshremote"
	"github.com/egoist/mygo"
)

const (
	defaultWebUIPort  = 5754
	remoteInstallName = "QSICK"
)

type remoteInfo struct {
	Home          string
	OSName        string
	DistroID      string
	DistroLike    string
	Arch          string
	PackageMgr    string
	Python        string
	PythonOK      bool
	UV            string
	UVOK          bool
	Git           string
	GitOK         bool
	Screen        string
	ScreenOK      bool
	Installed     bool
	Version       string
	Commit        string
	RuntimeOK     bool
	RuntimeLibsOK bool
	RuntimeVer    string
	VenvOK        bool
	DiskBytes     int64
	DiskFree      int64
	DiskTotal     int64
	IP            string
}

type Launcher struct {
	mu       sync.Mutex
	settings Settings
	version  string
	progress *progressState

	remote      *sshremote.Client
	password    string
	connErr     error
	connectMu   sync.Mutex
	lastAttempt time.Time
	keepCancel  context.CancelFunc
	keepClient  *sshremote.Client

	checkMu    sync.Mutex
	checkAt    time.Time
	checkSteps []Step
	checkInfo  remoteInfo

	infoMu   sync.Mutex
	infoAt   time.Time
	infoData remoteInfo
	infoErr  error

	configMu   sync.Mutex
	configAt   time.Time
	webUIHost  string
	webUIPort  int
	oneBotPort int

	configEnsured bool
	ensureMu      sync.Mutex

	runMu     sync.Mutex
	runAt     time.Time
	runStatus RunStatus

	updateMu    sync.Mutex
	updateAt    time.Time
	updateStep  Step
	updateForce bool

	managerHashOnce sync.Once
	managerHash     string
	managerHashErr  error
	managerUpdate   managerUpdateCache

	remotePID int
	startedAt int64
}

func New() *Launcher {
	settings := loadSettings()
	launcher := &Launcher{
		settings: settings,
		version:  "0.1.0",
		progress: newProgressState(),
	}
	launcher.password = passwordPlain(settings)
	return launcher
}

func (l *Launcher) Version() string { return l.version }

// ServerState is the first wizard gate: configuration exists AND is reachable.
func (l *Launcher) ServerState() ServerState {
	l.mu.Lock()
	settings := l.settings
	l.mu.Unlock()
	state := ServerState{
		Configured: strings.TrimSpace(settings.Server.Host) != "" && strings.TrimSpace(settings.Server.User) != "",
		Host:       settings.Server.Host,
		Port:       settings.Server.Port,
		User:       settings.Server.User,
		Auth:       settings.Server.Auth,
		KeyPath:    settings.Server.KeyPath,
		Remember:   settings.Server.Remember,
	}
	if !state.Configured {
		state.Error = "尚未配置 SSH 服务器"
		return state
	}
	if l.remote != nil && l.remote.Connected() {
		probe := l.remote.Probe()
		state.Connected = true
		state.Home = probe.Home
		state.Distro = probe.OSName
		state.DistroID = probe.DistroID
		state.DistroLike = probe.DistroLike
		state.PackageMgr = probe.PackageMgr
		state.ConnectedAt = l.remote.ConnectedAt()
		return state
	}
	l.mu.Lock()
	recent := time.Since(l.lastAttempt) < 4*time.Second
	lastErr := l.connErr
	l.mu.Unlock()
	if recent && lastErr != nil {
		state.Error = lastErr.Error()
		return state
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if err := l.ensureConnected(ctx); err != nil {
		l.mu.Lock()
		l.connErr = err
		l.lastAttempt = time.Now()
		l.mu.Unlock()
		state.Error = err.Error()
		return state
	}
	probe := l.remote.Probe()
	state.Connected = true
	state.Home = probe.Home
	state.Distro = probe.OSName
	state.DistroID = probe.DistroID
	state.DistroLike = probe.DistroLike
	state.PackageMgr = probe.PackageMgr
	state.ConnectedAt = l.remote.ConnectedAt()
	return state
}

func (l *Launcher) ChooseKeyFile() (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "选择 SSH 私钥文件"})
	if err != nil {
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	return paths[0], nil
}

func (l *Launcher) ConnectServer(input ServerInput) error {
	input.Host = strings.TrimSpace(input.Host)
	input.User = strings.TrimSpace(input.User)
	input.KeyPath = strings.TrimSpace(input.KeyPath)
	if input.Host == "" {
		return errors.New("服务器地址不能为空")
	}
	if input.User == "" {
		return errors.New("用户名不能为空")
	}
	if input.Auth != "key" && input.Auth != "password" {
		return errors.New("请选择密码或秘钥连接")
	}
	if input.Port <= 0 || input.Port > 65535 {
		input.Port = 22
	}
	if input.Auth == "key" && input.KeyPath == "" {
		return errors.New("请选择 SSH 私钥文件")
	}
	if input.Auth == "password" && input.Password == "" {
		return errors.New("请输入 SSH 密码")
	}
	cfg := sshremote.Config{
		Host: input.Host, Port: input.Port, User: input.User,
		Auth: input.Auth, Password: input.Password, KeyPath: input.KeyPath,
	}
	remote := sshremote.New(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	l.connectMu.Lock()
	err := remote.Connect(ctx)
	if err == nil {
		probe := remote.Probe()
		if probe.Home == "" {
			probe.Home = "/root"
		}
		l.mu.Lock()
		if l.remote != nil && l.remote != remote {
			l.remote.Close()
		}
		l.remote = remote
		l.connErr = nil
		l.configEnsured = false
		l.updateMu.Lock()
		l.updateAt = time.Time{}
		l.updateMu.Unlock()
		l.settings.Server = ServerSettings{
			Host: input.Host, Port: input.Port, User: input.User,
			Auth: input.Auth, KeyPath: input.KeyPath, Remember: input.Remember,
		}
		l.password = input.Password
		if input.Auth == "password" && input.Remember {
			if sealErr := sealPassword(&l.settings, input.Password); sealErr != nil {
				l.mu.Unlock()
				l.connectMu.Unlock()
				return sealErr
			}
		} else {
			l.settings.Server.Password = ""
		}
		previous := l.settings.Server
		sameTarget := previous.Host == input.Host && previous.User == input.User && previous.Port == input.Port
		if !sameTarget || l.settings.InstallDir == "" {
			l.settings.InstallDir = filepath.ToSlash(filepath.Join(probe.Home, remoteInstallName))
		}
		settings := l.settings
		l.mu.Unlock()
		l.connectMu.Unlock()
		if err := saveSettings(settings); err != nil {
			return err
		}
		l.startKeepalive(remote)
		return nil
	}
	l.connectMu.Unlock()
	l.mu.Lock()
	l.connErr = err
	l.lastAttempt = time.Now()
	l.mu.Unlock()
	return err
}

// ForgetServer clears the persisted target and the live connection.
func (l *Launcher) ForgetServer() error {
	l.mu.Lock()
	if l.keepCancel != nil {
		l.keepCancel()
		l.keepCancel = nil
	}
	if l.remote != nil {
		l.remote.Close()
		l.remote = nil
	}
	l.password = ""
	l.settings.Server = ServerSettings{Port: 22}
	l.settings.InstallDir = ""
	settings := l.settings
	l.mu.Unlock()
	return saveSettings(settings)
}

func (l *Launcher) ensureConnected(ctx context.Context) error {
	l.mu.Lock()
	existing := l.remote
	settings := l.settings
	password := l.password
	l.mu.Unlock()
	if existing != nil && existing.Connected() {
		return nil
	}
	if strings.TrimSpace(settings.Server.Host) == "" || strings.TrimSpace(settings.Server.User) == "" {
		return errNoServer
	}
	if settings.Server.Auth == "password" && password == "" {
		return errors.New("记住的密码不可用，请输入 SSH 密码")
	}
	cfg := sshremote.Config{
		Host: settings.Server.Host, Port: settings.Server.Port, User: settings.Server.User,
		Auth: settings.Server.Auth, Password: password, KeyPath: settings.Server.KeyPath,
	}
	remote := sshremote.New(cfg)
	l.connectMu.Lock()
	defer l.connectMu.Unlock()
	if err := remote.Connect(ctx); err != nil {
		l.mu.Lock()
		l.connErr = err
		l.lastAttempt = time.Now()
		l.mu.Unlock()
		return err
	}
	l.mu.Lock()
	if l.remote != nil && l.remote != remote {
		l.remote.Close()
	}
	l.remote = remote
	l.connErr = nil
	probe := remote.Probe()
	if probe.Home != "" && l.settings.InstallDir == "" {
		l.settings.InstallDir = filepath.ToSlash(filepath.Join(probe.Home, remoteInstallName))
	}
	l.mu.Unlock()
	l.startKeepalive(remote)
	return nil
}

func (l *Launcher) startKeepalive(remote *sshremote.Client) {
	l.mu.Lock()
	if l.keepClient == remote && l.keepCancel != nil {
		l.mu.Unlock()
		return
	}
	if l.keepCancel != nil {
		l.keepCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.keepCancel = cancel
	l.keepClient = remote
	l.mu.Unlock()
	go remote.Keepalive(ctx, 15*time.Second, func(err error) {
		l.mu.Lock()
		l.connErr = fmt.Errorf("SSH 心跳失败: %w", err)
		l.lastAttempt = time.Now()
		l.mu.Unlock()
	})
}

func (l *Launcher) remoteReady() bool {
	l.mu.Lock()
	remote := l.remote
	l.mu.Unlock()
	return remote != nil && remote.Connected()
}

func (l *Launcher) installDir() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.InstallDir
}

func (l *Launcher) run(ctx context.Context, script string) (string, error) {
	if err := l.ensureConnected(ctx); err != nil {
		return "", err
	}
	l.mu.Lock()
	remote := l.remote
	l.mu.Unlock()
	return remote.Run(ctx, script)
}

// Ready means server reachable AND every setup step is ok.
func (l *Launcher) Ready() bool {
	if !l.remoteReady() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := l.ensureConnected(ctx); err != nil {
			return false
		}
	}
	for _, step := range l.Check() {
		if step.State != "ok" {
			return false
		}
	}
	return true
}

func (l *Launcher) updateCheckStep(ctx context.Context, info remoteInfo) Step {
	l.updateMu.Lock()
	if time.Since(l.updateAt) < 5*time.Minute {
		step := l.updateStep
		l.updateMu.Unlock()
		return step
	}
	l.updateMu.Unlock()
	step := Step{Key: "update", Label: "更新检查", State: "ok", Soft: true, Detail: "已安装"}
	if !info.Installed {
		step.Detail = "尚未安装 QSICK"
	} else {
		l.mu.Lock()
		skip := l.settings.SkipUpdateCheck
		dir := l.settings.InstallDir
		l.mu.Unlock()
		l.updateMu.Lock()
		force := l.updateForce
		l.updateForce = false
		l.updateMu.Unlock()
		if skip && !force {
			step.Detail = "已在设置中跳过更新检查"
		} else if dir != "" {
			q := shellQuote(dir)
			script := fmt.Sprintf("printf 'LOCAL='; git -C %s rev-parse HEAD 2>/dev/null || true; printf '\n'; printf 'REMOTE='; git -C %s ls-remote origin refs/heads/main 2>/dev/null | awk '{print $1}' | head -n1 || true; printf '\n'", q, q)
			output, err := l.run(ctx, script)
			var local, remote string
			for _, line := range strings.Split(output, "\n") {
				switch {
				case strings.HasPrefix(line, "LOCAL="):
					local = strings.TrimSpace(strings.TrimPrefix(line, "LOCAL="))
				case strings.HasPrefix(line, "REMOTE="):
					remote = strings.TrimSpace(strings.TrimPrefix(line, "REMOTE="))
				}
			}
			switch {
			case err != nil:
				step.State = "warn"
				step.Detail = "无法检查更新（服务器网络或 git 不可用）"
			case remote == "":
				step.State = "warn"
				step.Detail = "无法获取远端版本（离线或未配置 origin）"
			case local != "" && local == remote:
				step.Detail = "已是最新 " + local[:min(7, len(local))]
			case remote != "":
				step.State = "warn"
				step.Fix = "update"
				if len(remote) > 7 {
					remote = remote[:7]
				}
				step.Detail = "有新版本 " + remote
			}
		}
	}
	l.updateMu.Lock()
	l.updateAt = time.Now()
	l.updateStep = step
	l.updateMu.Unlock()
	return step
}

func (l *Launcher) Check() []Step {
	l.checkMu.Lock()
	if time.Since(l.checkAt) < 2*time.Second && len(l.checkSteps) > 0 {
		steps := append([]Step(nil), l.checkSteps...)
		l.checkMu.Unlock()
		return steps
	}
	l.checkMu.Unlock()
	l.mu.Lock()
	startupMode := l.settings.StartupMode
	l.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := l.ensureConnected(ctx); err != nil {
		steps := []Step{
			{Key: "uv", Label: "uv", State: "pending", Detail: "等待 SSH 服务器连接"},
			{Key: "python", Label: "Python", State: "pending", Detail: "等待 SSH 服务器连接"},
			{Key: "screen", Label: "screen", State: "pending", Detail: "等待 SSH 服务器连接"},
			{Key: "qsick", Label: "QSICK", State: "pending", Detail: "等待 SSH 服务器连接"},
			{Key: "runtime", Label: "QQ 客户端", State: "pending", Detail: "等待 SSH 服务器连接"},
			{Key: "update", Label: "更新检查", State: "pending", Detail: "等待 SSH 服务器连接", Soft: true},
			{Key: "deps", Label: "依赖库", State: "pending", Detail: "等待 SSH 服务器连接"},
		}
		l.setCheck(steps)
		return steps
	}
	info, err := l.remoteInfoCached(ctx)
	if err != nil {
		steps := []Step{{Key: "uv", Label: "uv", State: "fail", Detail: err.Error(), Fix: "uv"}}
		l.setCheck(steps)
		return steps
	}
	steps := make([]Step, 0, 6)
	if info.UVOK {
		steps = append(steps, Step{Key: "uv", Label: "uv", State: "ok", Detail: info.UV})
	} else {
		steps = append(steps, Step{Key: "uv", Label: "uv", State: "fail", Detail: "服务器上未安装 uv", Fix: "uv"})
	}
	if info.PythonOK {
		steps = append(steps, Step{Key: "python", Label: "Python", State: "ok", Detail: info.Python})
	} else {
		steps = append(steps, Step{Key: "python", Label: "Python", State: "fail",
			Detail: info.Python + "（需要 3.12+，可由 uv 安装）", Fix: "python"})
	}
	if info.ScreenOK {
		steps = append(steps, Step{Key: "screen", Label: "screen", State: "ok", Detail: info.Screen})
	} else {
		steps = append(steps, Step{Key: "screen", Label: "screen", State: "fail",
			Detail: "服务器未安装 screen（用于 QSICK 持久运行）", Fix: "screen"})
	}
	if info.Installed {
		steps = append(steps, Step{Key: "qsick", Label: "QSICK", State: "ok",
			Detail: "源码 " + info.Version})
	} else {
		steps = append(steps, Step{Key: "qsick", Label: "QSICK", State: "fail",
			Detail: "服务器安装目录里没有 QSICK", Fix: "qsick"})
	}
	steps = append(steps, runtimeStep(info, startupMode))
	steps = append(steps, l.updateCheckStep(ctx, info))
	if info.VenvOK {
		steps = append(steps, Step{Key: "deps", Label: "依赖库", State: "ok", Detail: "uv 虚拟环境已就绪"})
	} else {
		steps = append(steps, Step{Key: "deps", Label: "依赖库", State: "fail",
			Detail: "依赖未同步（需要 uv sync）", Fix: "deps"})
	}
	l.checkMu.Lock()
	l.checkInfo = info
	l.setCheckLocked(steps)
	l.checkMu.Unlock()
	// The last setup step is the place where a missing qsick.json is
	// materialised from QSICK's own dataclass defaults. This is silent: it
	// does not add a step, and it preserves an existing valid config.
	if info.Installed && info.VenvOK {
		l.ensureMu.Lock()
		if !l.configEnsured {
			if err := l.ensureRemoteWebUIConfig(ctx); err == nil {
				l.configEnsured = true
				l.configMu.Lock()
				l.configAt = time.Time{}
				l.configMu.Unlock()
			}
		}
		l.ensureMu.Unlock()
	}
	return steps
}

// runtimeStep builds the QQ client step. In signature mode the step stays
// visible (the wizard expects it in its fixed order) but is satisfied/skipped,
// so neither the wizard nor Ready blocks on headlessClient/LinuxQQ.
func runtimeStep(info remoteInfo, startupMode string) Step {
	step := Step{Key: "runtime", Label: "QQ 客户端"}
	if startupMode == StartupModeSignature {
		step.State = "ok"
		step.Detail = "签名模式已跳过（不需要 LinuxQQ 客户端）"
		return step
	}
	switch {
	case info.RuntimeOK && info.RuntimeLibsOK:
		step.State = "ok"
		step.Detail = "已就绪"
	case info.RuntimeOK:
		step.State = "fail"
		step.Detail = "LinuxQQ 缺少系统运行库（如 libgtk-3-0），启动会失败"
		step.Fix = "runtime"
	default:
		step.State = "fail"
		step.Detail = "未准备 LinuxQQ 客户端"
		step.Fix = "runtime"
	}
	return step
}

func (l *Launcher) ensureRemoteWebUIConfig(ctx context.Context) error {
	l.mu.Lock()
	dir := l.settings.InstallDir
	l.mu.Unlock()
	if dir == "" {
		return errors.New("服务器安装目录为空")
	}
	q := shellQuote(dir)
	script := fmt.Sprintf(`cd %s
if [ ! -x .venv/bin/python ]; then exit 0; fi
PYTHONPATH="$PWD/src" .venv/bin/python - <<'PY'
import json
from dataclasses import asdict
from pathlib import Path
from qsick.config import RuntimeConfig

path = Path("qsick.json")
if path.is_file():
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        raise SystemExit(f"cannot read existing qsick.json: {exc}")
    if not isinstance(data, dict):
        raise SystemExit("qsick.json must be an object")
    webui = data.get("webui")
    if not isinstance(webui, dict):
        webui = {}
        data["webui"] = webui
    if webui.get("host") == "0.0.0.0":
        raise SystemExit(0)
    webui["host"] = "0.0.0.0"
else:
    data = asdict(RuntimeConfig())
    data.setdefault("webui", {})["host"] = "0.0.0.0"
path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
PY
`, q)
	_, err := l.run(ctx, script)
	return err
}

func (l *Launcher) setCheck(steps []Step) {
	l.checkMu.Lock()
	l.checkAt = time.Now()
	l.checkSteps = steps
	l.checkMu.Unlock()
}

func (l *Launcher) setCheckLocked(steps []Step) {
	l.checkAt = time.Now()
	l.checkSteps = steps
}

func (l *Launcher) readRemoteInfo(ctx context.Context) (remoteInfo, error) {
	l.mu.Lock()
	dir := l.settings.InstallDir
	l.mu.Unlock()
	q := shellQuote(dir)
	script := fmt.Sprintf(linuxQQDepsShell+`export PATH="$HOME/.local/bin:$PATH"
printf 'HOME=%%s\n' "$HOME"
printf 'OSNAME='; (. /etc/os-release 2>/dev/null && printf '%%s' "${PRETTY_NAME:-${NAME:-Linux}}") || printf 'Linux'; printf '\n'
printf 'ID='; (. /etc/os-release 2>/dev/null && printf '%%s' "$ID") || true; printf '\n'
printf 'LIKE='; (. /etc/os-release 2>/dev/null && printf '%%s' "$ID_LIKE") || true; printf '\n'
printf 'ARCH='; uname -m; printf '\n'
printf 'PKG='; if command -v apt-get >/dev/null 2>&1; then echo apt; elif command -v dnf >/dev/null 2>&1; then echo dnf; elif command -v yum >/dev/null 2>&1; then echo yum; elif command -v pacman >/dev/null 2>&1; then echo pacman; elif command -v zypper >/dev/null 2>&1; then echo zypper; elif command -v apk >/dev/null 2>&1; then echo apk; else echo unknown; fi
printf 'UVOK='; command -v uv >/dev/null 2>&1 && echo 1 || echo 0
printf 'UV='; uv --version 2>/dev/null | head -n1 || true; printf '\n'
printf 'PYOK='; if command -v uv >/dev/null 2>&1 && uv python find 3.12 >/dev/null 2>&1; then echo 1; else python3 -c 'import sys; print(1 if sys.version_info >= (3,12) else 0)' 2>/dev/null || echo 0; fi
printf 'PY='; if command -v uv >/dev/null 2>&1; then uv python find 3.12 2>/dev/null || python3 --version 2>/dev/null || true; else python3 --version 2>/dev/null || true; fi; printf '\n'
printf 'GITOK='; command -v git >/dev/null 2>&1 && echo 1 || echo 0
printf 'GIT='; git --version 2>/dev/null || true; printf '\n'
printf 'SCREENOK='; command -v screen >/dev/null 2>&1 && echo 1 || echo 0
printf 'SCREEN='; screen --version 2>/dev/null || true; printf '\n'
printf 'INSTALLED='; test -f %s/pyproject.toml && test -d %s/src/qsick && echo 1 || echo 0
printf 'VERSION='; sed -n 's/^__version__ = "\(.*\)"/\1/p' %s/src/qsick/__init__.py 2>/dev/null | head -n1 || true; printf '\n'
printf 'COMMIT='; git -C %s rev-parse --short HEAD 2>/dev/null || true; printf '\n'
printf 'RUNOK='; test -f %s/headlessClient/LinuxQQ/qq && test -f %s/headlessClient/LinuxQQ/resources/app/wrapper.node && echo 1 || echo 0
printf 'RUNVER='; test -f %s/headlessClient/LinuxQQ/linux-client.json && sed -n 's/.*"version"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' %s/headlessClient/LinuxQQ/linux-client.json | head -n1 || true; printf '\n'
printf 'RUNLIBOK='; if qsick_linuxqq_libs_missing; then echo 0; else echo 1; fi; printf '\n'
printf 'VENVOK='; if [ -x %s/.venv/bin/python ] && (cd %s && uv sync --check >/dev/null 2>&1); then echo 1; else echo 0; fi
printf 'DISK='; du -sb %s 2>/dev/null | cut -f1 || echo 0
printf 'DF='; df -Pk %s 2>/dev/null | awk 'NR==2 {print $2" "$4}' || true; printf '\n'
printf 'IP='; hostname -I 2>/dev/null | awk '{print $1}' || true; printf '\n'
`, q, q, q, q, q, q, q, q, q, q, q, q)
	output, err := l.run(ctx, script)
	if err != nil {
		return remoteInfo{}, err
	}
	var info remoteInfo
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch key {
		case "HOME":
			info.Home = value
		case "OSNAME":
			info.OSName = value
		case "ID":
			info.DistroID = value
		case "LIKE":
			info.DistroLike = value
		case "ARCH":
			info.Arch = value
		case "PKG":
			info.PackageMgr = value
		case "UVOK":
			info.UVOK = value == "1"
		case "UV":
			info.UV = value
		case "PYOK":
			info.PythonOK = value == "1"
		case "PY":
			info.Python = value
		case "GITOK":
			info.GitOK = value == "1"
		case "GIT":
			info.Git = value
		case "SCREENOK":
			info.ScreenOK = value == "1"
		case "SCREEN":
			info.Screen = value
		case "INSTALLED":
			info.Installed = value == "1"
		case "VERSION":
			info.Version = value
		case "COMMIT":
			info.Commit = value
		case "RUNOK":
			info.RuntimeOK = value == "1"
		case "RUNLIBOK":
			info.RuntimeLibsOK = value == "1"
		case "RUNVER":
			info.RuntimeVer = value
		case "VENVOK":
			info.VenvOK = value == "1"
		case "DISK":
			info.DiskBytes, _ = strconv.ParseInt(value, 10, 64)
		case "DF":
			parts := strings.Fields(value)
			if len(parts) == 2 {
				total, _ := strconv.ParseInt(parts[0], 10, 64)
				free, _ := strconv.ParseInt(parts[1], 10, 64)
				info.DiskTotal, info.DiskFree = total*1024, free*1024
			}
		case "IP":
			info.IP = value
		}
	}
	return info, nil
}

func (l *Launcher) remoteInfoCached(ctx context.Context) (remoteInfo, error) {
	l.infoMu.Lock()
	if time.Since(l.infoAt) < 2*time.Second {
		info, err := l.infoData, l.infoErr
		l.infoMu.Unlock()
		return info, err
	}
	l.infoMu.Unlock()
	info, err := l.readRemoteInfo(ctx)
	l.infoMu.Lock()
	l.infoAt = time.Now()
	l.infoData = info
	l.infoErr = err
	l.infoMu.Unlock()
	return info, err
}

func (l *Launcher) refreshRemoteConfig(ctx context.Context) {
	l.configMu.Lock()
	if time.Since(l.configAt) < 2*time.Second {
		l.configMu.Unlock()
		return
	}
	l.configMu.Unlock()
	l.mu.Lock()
	dir := l.settings.InstallDir
	l.mu.Unlock()
	if dir == "" {
		return
	}
	script := fmt.Sprintf("cat %s/qsick.json 2>/dev/null || true", shellQuote(dir))
	output, err := l.run(ctx, script)
	if err != nil {
		return
	}
	var payload struct {
		WebUI struct {
			Host string `json:"host"`
			Port int    `json:"port"`
		} `json:"webui"`
		OneBot struct {
			Port int `json:"port"`
		} `json:"onebot"`
	}
	if json.Unmarshal([]byte(output), &payload) != nil {
		return
	}
	l.configMu.Lock()
	if payload.WebUI.Host != "" {
		l.webUIHost = payload.WebUI.Host
	}
	if payload.WebUI.Port > 0 {
		l.webUIPort = payload.WebUI.Port
	}
	if payload.OneBot.Port > 0 {
		l.oneBotPort = payload.OneBot.Port
	}
	l.configAt = time.Now()
	l.configMu.Unlock()
}

func (l *Launcher) remoteWebUIPort() int {
	l.configMu.Lock()
	defer l.configMu.Unlock()
	if l.webUIPort > 0 {
		return l.webUIPort
	}
	return defaultWebUIPort
}

func (l *Launcher) Info() Info {
	l.mu.Lock()
	settings := l.settings
	installDir := settings.InstallDir
	l.mu.Unlock()
	info := Info{Version: l.version, InstallDir: installDir, Settings: settings}
	info.StartupModeMissing = !settings.startupModePresent
	// Never send the encrypted password back to the page. SaveSettings preserves
	// the server block server-side; the UI only needs to know whether it exists.
	info.Settings.Server.Password = ""
	info.Runtime.Skipped = settings.StartupMode == StartupModeSignature
	info.DownloadDir = l.DownloadDir()
	info.Build.Go = "go"
	state := l.ServerState()
	info.Server = state
	info.WebUI.URL = l.WebUIURL()
	info.WebUI.Port = l.remoteWebUIPort()
	info.OneBot.Port = 3000
	if state.Connected {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		l.refreshRemoteConfig(ctx)
		cancel()
		info.WebUI.Port = l.remoteWebUIPort()
		l.configMu.Lock()
		onebot := l.oneBotPort
		l.configMu.Unlock()
		info.WebUI.URL = fmt.Sprintf("http://%s:%d/", state.Host, info.WebUI.Port)
		if onebot > 0 {
			info.OneBot.Port = onebot
		}
	}
	info.Manager = l.managerUpdateInfo()
	if !state.Connected {
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	remoteInfo, err := l.remoteInfoCached(ctx)
	if err == nil {
		info.InstallDir = installDir
		info.UV.OK = remoteInfo.UVOK
		info.UV.Version = remoteInfo.UV
		info.UV.Path = "~/.local/bin/uv"
		info.Python.OK = remoteInfo.PythonOK
		info.Python.Version = remoteInfo.Python
		info.Python.Path = "python3"
		info.Git.OK = remoteInfo.GitOK
		info.Git.Version = remoteInfo.Git
		info.QSICK.Installed = remoteInfo.Installed
		info.QSICK.Version = remoteInfo.Version
		info.QSICK.Mode = "source"
		info.QSICK.Exe = installDir + "/src/qsick/__main__.py"
		info.QSICK.Commit = remoteInfo.Commit
		info.Runtime.Ready = remoteInfo.RuntimeOK
		info.Runtime.Version = remoteInfo.RuntimeVer
		info.Runtime.Bytes = remoteInfo.DiskBytes
		info.Runtime.Measured = remoteInfo.DiskBytes > 0
		info.System = SystemSnapshot{
			Ready: true, OS: remoteInfo.OSName, Version: remoteInfo.DistroID,
			Build: remoteInfo.DistroLike, Arch: remoteInfo.Arch,
		}
		info.Disk = DiskSnapshot{Measured: true, Bytes: remoteInfo.DiskBytes,
			Free: remoteInfo.DiskFree, Total: remoteInfo.DiskTotal, Drive: "/"}
		info.Net.Ready = true
		info.Net.IP = remoteInfo.IP
		info.Net.ISP = state.PackageMgr
		update := l.updateCheckStep(ctx, remoteInfo)
		info.Update.Checked = update.State != "pending"
		info.Update.Current = remoteInfo.Commit
		info.Update.HasUpdate = update.Fix == "update"
		info.Update.Latest = update.Detail
		if update.Fix == "update" {
			info.Update.Latest = strings.TrimSpace(strings.TrimPrefix(update.Detail, "有新版本"))
		}
	}
	return info
}

func (l *Launcher) ChooseDir() (string, error) { return l.InstallDir(), nil }

func (l *Launcher) InstallDir() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.InstallDir
}

func (l *Launcher) SetDir(dir string) error {
	dir = normalizedInstallDir(dir)
	if dir == "" {
		return errors.New("安装目录不能为空")
	}
	l.mu.Lock()
	l.settings.InstallDir = dir
	settings := l.settings
	l.mu.Unlock()
	return saveSettings(settings)
}

func (l *Launcher) ChooseExistingQSICK() (string, error) { return "", nil }

func (l *Launcher) SaveSettings(settings Settings) error {
	l.mu.Lock()
	previousMode := l.settings.StartupMode
	settings.InstallDir = l.settings.InstallDir
	settings.Server = l.settings.Server
	// startup_mode is maintained by the mode chooser / settings select. If the
	// form omits it (or sends an unknown value), keep the existing valid mode;
	// never default it to normal before the user has chosen.
	if validStartupMode(settings.StartupMode) {
		settings.startupModePresent = true
	} else if validStartupMode(l.settings.StartupMode) {
		settings.StartupMode = l.settings.StartupMode
		settings.startupModePresent = true
	} else {
		settings.StartupMode = ""
		settings.startupModePresent = l.settings.startupModePresent
	}
	switch settings.UVMirror {
	case MirrorTsinghua, MirrorAliyun, MirrorUSTC, MirrorNone:
	default:
		settings.UVMirror = MirrorTsinghua
	}
	switch settings.Theme {
	case ThemeLight, ThemeDark, ThemeSystem:
	default:
		settings.Theme = ThemeSystem
	}
	l.settings = settings
	l.mu.Unlock()
	if err := saveSettings(settings); err != nil {
		return err
	}
	if settings.StartupMode != previousMode {
		// The setup wizard caches Check() for two seconds; a mode change changes
		// whether the runtime step is required, so force the next poll to refresh.
		l.checkMu.Lock()
		l.checkAt = time.Time{}
		l.checkSteps = nil
		l.checkMu.Unlock()
	}
	return nil
}

func (l *Launcher) DownloadDir() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.settings.DownloadDir != "" {
		return l.settings.DownloadDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Downloads")
}

func (l *Launcher) ChooseDownloadDir() (string, error) { return "", nil }

func (l *Launcher) SaveDownloadAs(id string) (string, error) { return "", nil }

func (l *Launcher) Downloads() []DownloadEntry { return nil }

func (l *Launcher) OpenDownloadsFolder() error     { return nil }
func (l *Launcher) OpenDownload(id string) error   { return nil }
func (l *Launcher) RevealDownload(id string) error { return nil }

func (l *Launcher) OpenInstallDir() error { return nil }
func (l *Launcher) OpenConfig() error     { return nil }
func (l *Launcher) OpenLogsDir() error    { return nil }
func (l *Launcher) LogPath() string       { return filepath.Join(dataPath("logs"), "manager.log") }

func (l *Launcher) OpenSite() error {
	return mygo.Shell.OpenExternal("https://www.sickcc.online/QSICK/")
}

func (l *Launcher) OpenGroup() error {
	return mygo.Shell.OpenExternal("https://qm.qq.com/q/IDnnkW9eSs")
}

func (l *Launcher) OpenRepository() error {
	return mygo.Shell.OpenExternal("https://github.com/ZY-Zone/QSICK--QQ_NT-Bridge")
}

func (l *Launcher) SiteURL() string { return "https://www.sickcc.online/QSICK/" }
func (l *Launcher) RepoURL() string { return "https://github.com/ZY-Zone/QSICK--QQ_NT-Bridge" }

func (l *Launcher) Platform() string { return "windows" }

func (l *Launcher) Progress() Progress { return l.progress.snapshot() }
func (l *Launcher) Console() []string  { return l.progress.logLines() }

func (l *Launcher) EnsureStartupRegistry() {}
func (l *Launcher) MaybeAutoStartQSICK() {
	// Do not auto-launch until the user has selected a startup mode.
	if !l.StartupModeKnown() {
		l.progress.logf("尚未选择启动模式，暂不自动启动 QSICK")
		return
	}
	if l.AutoStartQSICK() && l.Ready() {
		_, _ = l.Start()
	}
}
func (l *Launcher) AutoStartQSICK() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.AutoStartQSICK
}
func (l *Launcher) StartWithWindows() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.StartWithWindows
}
func (l *Launcher) SetStartupOptions(startWithWindows, autoStartQSICK bool) error {
	l.mu.Lock()
	l.settings.StartWithWindows = startWithWindows
	l.settings.AutoStartQSICK = autoStartQSICK
	settings := l.settings
	l.mu.Unlock()
	return saveSettings(settings)
}

func (l *Launcher) CheckUpdate() string {
	l.updateMu.Lock()
	l.updateAt = time.Time{}
	l.updateForce = true
	l.updateMu.Unlock()
	return "started"
}

func (l *Launcher) SkipUpdate() string {
	l.mu.Lock()
	l.settings.SkipUpdateCheck = true
	settings := l.settings
	l.mu.Unlock()
	_ = saveSettings(settings)
	l.updateMu.Lock()
	l.updateAt = time.Time{}
	l.updateForce = false
	l.updateMu.Unlock()
	return "skipped"
}

func (l *Launcher) UpdateInfo() UpdateInfo {
	return UpdateInfo{Checked: true, Current: "source"}
}
func (l *Launcher) ChooseRuntimeInstaller() (string, error) { return "", nil }
func (l *Launcher) UseRuntimeInstaller(path string) string  { return "" }
func (l *Launcher) Quit()                                   { go mygo.App.Quit() }

// AttachDownloads is kept for main.go compatibility; SSH downloads are remote
// and not represented in the local WebView download history.
func AttachDownloads(l *Launcher, page *mygo.Page) {}
