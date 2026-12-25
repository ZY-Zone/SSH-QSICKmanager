package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Step is one node of the environment flow rendered by the setup wizard.
type Step struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	Fix    string `json:"fix"`
	Soft   bool   `json:"soft"`
}

// ServerSettings is the persisted SSH target. Password is DPAPI-encrypted and
// is only kept when the user ticks "记住密码" on the connection form.
type ServerSettings struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Auth     string `json:"auth"` // password | key
	KeyPath  string `json:"key_path"`
	Password string `json:"password,omitempty"`
	Remember bool   `json:"remember_password"`
}

// Settings mirrors the original manager settings and adds the SSH target.
type Settings struct {
	InstallDir       string         `json:"install_dir"`
	QSICKSource      string         `json:"qsick_source"`
	RuntimeSource    string         `json:"runtime_source"`
	UVMirror         string         `json:"uv_mirror"`
	Theme            string         `json:"theme"`
	DownloadDir      string         `json:"download_dir"`
	SkipUpdateCheck  bool           `json:"skip_update_check"`
	AutoStartQSICK   bool           `json:"auto_start_qsick"`
	StartWithWindows bool           `json:"start_with_windows"`
	Server           ServerSettings `json:"server"`
	// StartupMode is "normal" or "signature"; omitted until the user chooses.
	// Existing configs without the key must trigger the startup prompt.
	StartupMode string `json:"startup_mode,omitempty"`
	// startupModePresent records whether the raw JSON had the startup_mode key.
	// It is used only for prompt detection and is never serialized.
	startupModePresent bool
}

// ServerInput is sent by the setup gate.
type RemoteDir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type RemoteListing struct {
	Path   string      `json:"path"`
	Parent string      `json:"parent"`
	Dirs   []RemoteDir `json:"dirs"`
}

type ServerInput struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Auth     string `json:"auth"`
	KeyPath  string `json:"key_path"`
	Password string `json:"password"`
	Remember bool   `json:"remember"`
}

// ServerState drives the first setup gate. Connected means a live SSH client
// exists (or can be established immediately), not merely that settings exist.
type ServerState struct {
	Configured  bool   `json:"configured"`
	Connected   bool   `json:"connected"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Auth        string `json:"auth"`
	KeyPath     string `json:"key_path"`
	Remember    bool   `json:"remember"`
	Error       string `json:"error"`
	Home        string `json:"home"`
	Distro      string `json:"distro"`
	DistroID    string `json:"distro_id"`
	DistroLike  string `json:"distro_like"`
	PackageMgr  string `json:"package_mgr"`
	ConnectedAt int64  `json:"connected_at"`
}

// Info is the single snapshot consumed by the overview page.
type Info struct {
	Version     string `json:"version"`
	InstallDir  string `json:"install_dir"`
	DownloadDir string `json:"download_dir"`
	QSICK       struct {
		Installed bool   `json:"installed"`
		Version   string `json:"version"`
		Exe       string `json:"exe"`
		Mode      string `json:"mode"`
		Commit    string `json:"commit"`
	} `json:"qsick"`
	Python struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Path    string `json:"path"`
	} `json:"python"`
	UV struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Path    string `json:"path"`
	} `json:"uv"`
	Git struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	} `json:"git"`
	Build struct {
		Go         string `json:"go"`
		Revision   string `json:"revision"`
		CommitTime string `json:"commit_time"`
	} `json:"build"`
	Runtime struct {
		Ready    bool   `json:"ready"`
		Version  string `json:"version"`
		Bytes    int64  `json:"bytes"`
		Files    int    `json:"files"`
		Measured bool   `json:"measured"`
		// Skipped means signature mode skipped the LinuxQQ client requirement.
		Skipped bool `json:"skipped"`
	} `json:"runtime"`
	WebUI struct {
		URL  string `json:"url"`
		Port int    `json:"port"`
	} `json:"webui"`
	OneBot struct {
		Port int `json:"port"`
	} `json:"onebot"`
	Update struct {
		Checked   bool   `json:"checked"`
		HasUpdate bool   `json:"has_update"`
		Current   string `json:"current"`
		Latest    string `json:"latest"`
	} `json:"update"`
	Manager  ManagerUpdateInfo `json:"manager"`
	Net      NetSnapshot       `json:"net"`
	System   SystemSnapshot    `json:"system"`
	Disk     DiskSnapshot      `json:"disk"`
	Settings Settings          `json:"settings"`
	Server   ServerState       `json:"server"`
	// StartupModeMissing means settings.json has no startup_mode key yet.
	StartupModeMissing bool `json:"startup_mode_missing"`
}

type Progress struct {
	Step    string  `json:"step"`
	Label   string  `json:"label"`
	Item    float64 `json:"item"`
	Total   float64 `json:"total"`
	Running bool    `json:"running"`
	Error   string  `json:"error"`
	Detail  string  `json:"detail"`
}

type RunStatus struct {
	Running   bool   `json:"running"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"started_at"`
	Ours      bool   `json:"ours"`
	External  bool   `json:"external"`
	URL       string `json:"url"`
	Hint      string `json:"hint"`
}

type DownloadEntry struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Path       string `json:"path"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
	Size       int64  `json:"size"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	Exists     bool   `json:"exists"`
}

type ManagerUpdateInfo struct {
	CurrentSHA256  string `json:"current_sha256"`
	LatestSHA256   string `json:"latest_sha256"`
	Tag            string `json:"tag"`
	Checked        bool   `json:"checked"`
	Checking       bool   `json:"checking"`
	HasUpdate      bool   `json:"has_update"`
	Downloading    bool   `json:"downloading"`
	DownloadedPath string `json:"downloaded_path"`
	Error          string `json:"error"`
}

type NetSnapshot struct {
	Ready       bool    `json:"ready"`
	Err         string  `json:"err"`
	UpdatedAt   int64   `json:"updated_at"`
	IP          string  `json:"ip"`
	City        string  `json:"city"`
	Region      string  `json:"region"`
	Country     string  `json:"country"`
	ISP         string  `json:"isp"`
	Timezone    string  `json:"timezone"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	WeatherText string  `json:"weather_text"`
	Code        int     `json:"code"`
	Temp        float64 `json:"temp"`
	Feels       float64 `json:"feels"`
	High        float64 `json:"high"`
	Low         float64 `json:"low"`
	Humidity    float64 `json:"humidity"`
	Wind        float64 `json:"wind"`
}

type SystemSnapshot struct {
	Ready    bool   `json:"ready"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Build    string `json:"build"`
	Arch     string `json:"arch"`
	WebView2 string `json:"webview2"`
}

type DiskSnapshot struct {
	Measured bool   `json:"measured"`
	Bytes    int64  `json:"bytes"`
	Files    int    `json:"files"`
	Free     int64  `json:"free"`
	Total    int64  `json:"total"`
	Drive    string `json:"drive"`
}

type FramePolicy struct {
	Blocked bool   `json:"blocked"`
	Reason  string `json:"reason"`
}

type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Tag       string `json:"tag"`
	HasUpdate bool   `json:"has_update"`
	Error     string `json:"error"`
	Checked   bool   `json:"checked"`
}

// progressState is the same shape the original setup page has always consumed.
type progressState struct {
	mu     sync.Mutex
	value  Progress
	lines  []string
	maxLen int
}

func newProgressState() *progressState { return &progressState{maxLen: 400} }

func (p *progressState) set(step, label, detail string, item, total float64, running bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.value = Progress{Step: clean(step), Label: clean(label), Item: clamp01(item),
		Total: clamp01(total), Running: running, Detail: clean(detail)}
}

func (p *progressState) setError(step string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.value.Running = false
	p.value.Step = clean(step)
	p.value.Error = clean(err.Error())
}

func (p *progressState) finish(label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.value = Progress{Step: "done", Label: clean(label), Item: 1, Total: 1}
}

func (p *progressState) snapshot() Progress {
	p.mu.Lock()
	defer p.mu.Unlock()
	value := p.value
	value.Step = clean(value.Step)
	value.Label = clean(value.Label)
	value.Detail = clean(value.Detail)
	value.Error = clean(value.Error)
	return value
}

func (p *progressState) logf(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	line := clean(fmt.Sprintf(format, args...))
	p.lines = append(p.lines, line)
	if len(p.lines) > p.maxLen {
		p.lines = p.lines[len(p.lines)-p.maxLen:]
	}
}

func (p *progressState) logLines() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.lines))
	copy(out, p.lines)
	return out
}

func clean(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 8*1024 {
		value = value[:8*1024]
	}
	return value
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

const (
	SourceGitHub   = "github"
	SourceGHV4     = "gh-v4"
	SourceGHV6     = "gh-v6"
	SourceGHMain   = "gh-main"
	SourceGHProxy  = "gh-proxy"
	SourceServer   = "server"
	MirrorTsinghua = "tsinghua"
	MirrorAliyun   = "aliyun"
	MirrorUSTC     = "ustc"
	MirrorNone     = "none"
	ThemeSystem    = "system"
	ThemeLight     = "light"
	ThemeDark      = "dark"

	// StartupModeNormal keeps the existing launch command; StartupModeSignature
	// appends --signature and skips the LinuxQQ runtime requirement.
	StartupModeNormal    = "normal"
	StartupModeSignature = "signature"
)

var (
	configDirHook = defaultConfigDir
	now           = time.Now
)

func defaultConfigDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "SSH-QSICKmanager"), nil
}

func dataPath(name string) string {
	dir, err := configDirHook()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, name)
}

func cleanUTF8(value string) string { return clean(value) }
