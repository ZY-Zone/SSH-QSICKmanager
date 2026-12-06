package launcher

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	if err := json.Unmarshal(data, &settings); err != nil {
		return defaultSettings()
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
