package launcher

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

//go:embed quick_connect.json
var quickConfigFS embed.FS

// QuickConfigOption is one item in the overview quick-connect dropdown.
type QuickConfigOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

type quickConfigFile struct {
	Options []struct {
		ID          string         `json:"id"`
		Label       string         `json:"label"`
		Description string         `json:"description"`
		Profile     map[string]any `json:"profile"`
	} `json:"options"`
}

// QuickConfigAccount is a logged-in pipe session on the SSH server.
type QuickConfigAccount struct {
	UIN      string `json:"uin"`
	Nickname string `json:"nickname"`
	Port     int    `json:"port"`
	Session  string `json:"session"`
}

// QuickConfigResult reports the remote profile that was changed.
type QuickConfigResult struct {
	Option   string `json:"option"`
	Account  string `json:"account"`
	Nickname string `json:"nickname"`
	Path     string `json:"path"`
	ID       string `json:"id"`
	Added    bool   `json:"added"`
	Updated  bool   `json:"updated"`
}

func loadQuickConfig() (quickConfigFile, error) {
	raw, err := quickConfigFS.ReadFile("quick_connect.json")
	if err != nil {
		return quickConfigFile{}, err
	}
	var data quickConfigFile
	if err := json.Unmarshal(raw, &data); err != nil {
		return quickConfigFile{}, fmt.Errorf("quick_connect.json: %w", err)
	}
	if len(data.Options) == 0 {
		return quickConfigFile{}, errors.New("quick_connect.json: no options")
	}
	return data, nil
}

// QuickConfigOptions returns the embedded presets. The JSON is compiled into
// the manager and is never extracted into AppData.
func (l *Launcher) QuickConfigOptions() []QuickConfigOption {
	data, err := loadQuickConfig()
	if err != nil {
		return nil
	}
	out := make([]QuickConfigOption, 0, len(data.Options))
	for _, item := range data.Options {
		out = append(out, QuickConfigOption{ID: item.ID, Label: item.Label, Description: item.Description})
	}
	return out
}

func (l *Launcher) quickConfigOption(id string) (map[string]any, string, error) {
	data, err := loadQuickConfig()
	if err != nil {
		return nil, "", err
	}
	for _, item := range data.Options {
		if item.ID == strings.TrimSpace(id) {
			profile := make(map[string]any, len(item.Profile)+3)
			for key, value := range item.Profile {
				profile[key] = value
			}
			return profile, item.Label, nil
		}
	}
	return nil, "", fmt.Errorf("未知快速接入选项 %q", id)
}

func quickProfileID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

func isQuickUIN(value string) bool {
	if value == "" || len(value) > 20 {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func (l *Launcher) quickRemoteContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Second)
}

// QuickConfigAccounts asks each remote Pipe/dll session's own nowport through
// the SSH server's loopback. A session is online only when its DLL answers
// login.info with a real uin; a stale login-boot.json is not enough.
func (l *Launcher) QuickConfigAccounts() ([]QuickConfigAccount, error) {
	if l.signatureMode() {
		return nil, errors.New("签名模式不依赖 LinuxQQ 客户端，已跳过 Pipe 会话扫描")
	}
	dir := strings.TrimSpace(l.installDir())
	if dir == "" {
		return nil, errors.New("服务器安装目录为空，请先连接服务器")
	}
	q := shellQuote(dir)
	script := fmt.Sprintf(`set -e
ROOT=%s
PYTHON="$ROOT/.venv/bin/python"
[ -x "$PYTHON" ] || PYTHON=python3
"$PYTHON" - <<'PY'
import json
import urllib.error
import urllib.request
from pathlib import Path

root = Path(%s) / "headlessClient" / "Pipe" / "dll"
accounts = []
seen = set()
if root.is_dir():
    for entry in sorted(root.iterdir()):
        if not entry.is_dir():
            continue
        try:
            cfg = json.loads((entry / "qsick_pipe.json").read_text(encoding="utf-8"))
        except Exception:
            continue
        session = cfg.get("session") or {}
        port = int(session.get("nowport") or cfg.get("nowport") or session.get("port") or cfg.get("port") or 0)
        if port <= 0:
            continue
        body = json.dumps({"op": "login.info", "params": {}}).encode("utf-8")
        req = urllib.request.Request(
            "http://127.0.0.1:%%d/action" %% port,
            data=body, headers={"Content-Type": "application/json"}, method="POST")
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        try:
            with opener.open(req, timeout=2.5) as response:
                payload = json.loads(response.read(256 * 1024).decode("utf-8", "replace"))
        except Exception:
            continue
        if not isinstance(payload, dict) or payload.get("ok") is not True:
            continue
        data = payload.get("data") if isinstance(payload.get("data"), dict) else {}
        uin = str(data.get("uin") or data.get("user_id") or "").strip()
        if not (uin.isdigit() and uin != "0" and len(uin) <= 20) or uin in seen:
            continue
        seen.add(uin)
        accounts.append({
            "uin": uin,
            "nickname": str(data.get("nickname") or "").strip(),
            "port": port,
            "session": entry.name,
        })
print("QSICK_QUICK_ACCOUNTS " + json.dumps(accounts, ensure_ascii=False))
PY`, q, q)
	ctx, cancel := l.quickRemoteContext()
	defer cancel()
	output, err := l.run(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("读取服务器在线账号失败：%w", err)
	}
	const marker = "QSICK_QUICK_ACCOUNTS "
	index := strings.LastIndex(output, marker)
	if index < 0 {
		return nil, fmt.Errorf("服务器没有返回账号状态：%s", strings.TrimSpace(output))
	}
	line := strings.TrimSpace(output[index+len(marker):])
	if newline := strings.IndexByte(line, '\n'); newline >= 0 {
		line = line[:newline]
	}
	var accounts []QuickConfigAccount
	if err := json.Unmarshal([]byte(line), &accounts); err != nil {
		return nil, fmt.Errorf("解析服务器账号状态失败：%w", err)
	}
	return accounts, nil
}

// QuickConfigApply writes the selected preset into the chosen account's
// network_profiles/<uin>.json on the SSH server.
func (l *Launcher) QuickConfigApply(optionID, uin string) (QuickConfigResult, error) {
	result := QuickConfigResult{Option: optionID, Account: uin}
	uin = strings.TrimSpace(uin)
	if !isQuickUIN(uin) {
		return result, errors.New("账号 uin 无效")
	}
	profile, label, err := l.quickConfigOption(optionID)
	if err != nil {
		return result, err
	}
	result.Option = label
	dir := strings.TrimSpace(l.installDir())
	if dir == "" {
		return result, errors.New("服务器安装目录为空，请先连接服务器")
	}
	profile["instance"] = uin
	profile["enabled"] = true
	profile["protocol"] = "onebotv11"
	payload := map[string]any{
		"uin":     uin,
		"label":   label,
		"profile": profile,
		"id":      quickProfileID(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return result, err
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	q := shellQuote(dir)
	script := fmt.Sprintf(`set -e
ROOT=%s
PYTHON="$ROOT/.venv/bin/python"
[ -x "$PYTHON" ] || PYTHON=python3
"$PYTHON" - <<'PY'
import base64
import json
import socket
import time
from pathlib import Path

payload = json.loads(base64.b64decode(%q).decode("utf-8"))
uin = str(payload["uin"])
profile = payload["profile"]
root = Path(%s)
data_dir = "data"
try:
    cfg = json.loads((root / "qsick.json").read_text(encoding="utf-8"))
    if str(cfg.get("data_dir") or "").strip():
        data_dir = str(cfg["data_dir"]).strip()
except Exception:
    pass
data = Path(data_dir)
if not data.is_absolute():
    data = root / data
path = data / "network_profiles" / (uin + ".json")
profiles = []
if path.is_file():
    profiles = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(profiles, list):
        raise SystemExit("network profile is not a JSON array: " + str(path))
profile["updated_at"] = int(time.time())
added = False
updated = False
match_index = -1
for index, existing in enumerate(profiles):
    if not isinstance(existing, dict):
        continue
    same = existing.get("kind") == profile.get("kind")
    if same and profile.get("kind") == "ws_client":
        same = existing.get("url") == profile.get("url")
    elif same:
        same = (str(existing.get("port")) == str(profile.get("port")) and
                str(existing.get("host")) == str(profile.get("host")))
    if same:
        match_index = index
        break
if match_index < 0 and profile.get("kind") == "ws_server":
    port = int(profile.get("port") or 0)
    if port > 0:
        probe = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        try:
            probe.bind((str(profile.get("host") or "127.0.0.1"), port))
        except OSError as exc:
            raise SystemExit("端口 %%s:%%d 已被占用：%%s" %%
                             (str(profile.get("host") or "127.0.0.1"), port, exc))
        finally:
            probe.close()
if match_index >= 0:
    existing = profiles[match_index]
    profile["id"] = str(existing.get("id") or payload["id"])
    existing.update(profile)
    profiles[match_index] = existing
    updated = True
else:
    profile["id"] = payload["id"]
    profiles.append(profile)
    added = True
path.parent.mkdir(parents=True, exist_ok=True)
path.write_text(json.dumps(profiles, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
print("QSICK_QUICK_RESULT " + json.dumps({
    "option": payload["label"],
    "account": uin,
    "nickname": uin,
    "path": str(path),
    "id": profile["id"],
    "added": added,
    "updated": updated,
}, ensure_ascii=False))
PY`, q, encoded, q)
	ctx, cancel := l.quickRemoteContext()
	defer cancel()
	output, err := l.run(ctx, script)
	if err != nil {
		return result, fmt.Errorf("写入服务器网络配置失败：%w", err)
	}
	const marker = "QSICK_QUICK_RESULT "
	index := strings.LastIndex(output, marker)
	if index < 0 {
		return result, fmt.Errorf("服务器没有返回写入结果：%s", strings.TrimSpace(output))
	}
	line := strings.TrimSpace(output[index+len(marker):])
	if newline := strings.IndexByte(line, '\n'); newline >= 0 {
		line = line[:newline]
	}
	if err := json.Unmarshal([]byte(line), &result); err != nil {
		return result, fmt.Errorf("解析写入结果失败：%w", err)
	}
	return result, nil
}
