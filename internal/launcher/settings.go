package launcher

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func defaultSettings() Settings {
	return Settings{
		QSICKSource:   SourceGitHub,
		RuntimeSource: SourceGHV4,
		UVMirror:      MirrorTsinghua,
		Theme:         ThemeSystem,
	}
}

func settingsPath() (string, error) {
	dir, err := configDirHook()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "settings.json"), nil
}

func loadSettings() Settings {
	settings := defaultSettings()
	path, err := settingsPath()
	if err != nil {
		return settings
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return settings
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	present := rawStartupModePresent(data)
	if err := json.Unmarshal(data, &settings); err != nil {
		return defaultSettings()
	}
	// Presence is read from the raw JSON: a legacy config without the key must
	// keep StartupMode empty (and the key omitted) until the user chooses.
	settings.startupModePresent = present
	if !validStartupMode(settings.StartupMode) {
		settings.StartupMode = ""
	}
	if settings.QSICKSource == "" {
		settings.QSICKSource = SourceGitHub
	}
	if settings.RuntimeSource == "" {
		settings.RuntimeSource = SourceGHV4
	}
	if settings.UVMirror == "" {
		settings.UVMirror = MirrorTsinghua
	}
	if settings.Theme == "" {
		settings.Theme = ThemeSystem
	}
	if settings.Server.Port <= 0 {
		settings.Server.Port = 22
	}
	return settings
}

func saveSettings(settings Settings) error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

// validStartupMode reports whether mode is one of the supported startup modes.
func validStartupMode(mode string) bool {
	return mode == StartupModeNormal || mode == StartupModeSignature
}

// rawStartupModePresent reports whether the JSON object literally contains a
// startup_mode key. A legacy config without the key decodes to the same empty
// string as a config that has an invalid value, so the key presence must be
// checked against the raw JSON instead of the struct zero value.
func rawStartupModePresent(data []byte) bool {
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil {
		return false
	}
	_, ok := raw["startup_mode"]
	return ok
}

// StartupModeKnown reports whether the user has already selected a valid mode.
func (l *Launcher) StartupModeKnown() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return validStartupMode(l.settings.StartupMode)
}

// StartupModeMissing reports whether the settings file lacks the startup_mode
// key altogether. The startup UI prompts only in that case; once a mode is
// selected it is saved immediately and later polls no longer prompt.
func (l *Launcher) StartupModeMissing() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.settings.startupModePresent
}

// signatureMode reports whether signature mode is active.
func (l *Launcher) signatureMode() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.StartupMode == StartupModeSignature
}

// startupMode returns the in-memory startup mode ("" when unknown).
func (l *Launcher) startupMode() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.settings.StartupMode
}

// persistedStartupMode re-reads the startup mode from disk and refreshes the
// in-memory copy. Start and Restart use the persisted mode so restarting always
// keeps the mode the user last saved. It returns "" when no valid mode exists.
func (l *Launcher) persistedStartupMode() string {
	persisted := loadSettings()
	l.mu.Lock()
	l.settings.StartupMode = persisted.StartupMode
	l.settings.startupModePresent = persisted.startupModePresent
	l.mu.Unlock()
	if !validStartupMode(persisted.StartupMode) {
		return ""
	}
	return persisted.StartupMode
}

// SetStartupMode validates and immediately persists the chosen mode. It only
// changes the mode and never touches unrelated settings.
func (l *Launcher) SetStartupMode(mode string) error {
	if !validStartupMode(mode) {
		return fmt.Errorf("未知启动模式：%q", mode)
	}
	l.mu.Lock()
	l.settings.StartupMode = mode
	l.settings.startupModePresent = true
	settings := l.settings
	l.mu.Unlock()
	if err := saveSettings(settings); err != nil {
		return err
	}
	// The setup wizard caches Check() for two seconds. A mode change changes
	// whether the runtime step is required, so drop the cache immediately.
	l.checkMu.Lock()
	l.checkAt = time.Time{}
	l.checkSteps = nil
	l.checkMu.Unlock()
	return nil
}

// passwordPlain decrypts the persisted DPAPI secret. Empty means the user
// chose not to remember it and must type it on each launch.
func passwordPlain(settings Settings) string {
	encrypted := strings.TrimSpace(settings.Server.Password)
	if encrypted == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	if err != nil {
		return ""
	}
	plain, err := unprotectSecret(raw)
	if err != nil {
		return ""
	}
	return string(plain)
}

func sealPassword(settings *Settings, plain string) error {
	if plain == "" {
		settings.Server.Password = ""
		return nil
	}
	raw, err := protectSecret([]byte(plain))
	if err != nil {
		return err
	}
	settings.Server.Password = base64.StdEncoding.EncodeToString(raw)
	return nil
}

func normalizedInstallDir(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return strings.TrimRight(value, "/")
}

var errNoServer = errors.New("尚未配置 SSH 服务器")
