package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	managerUpdateAsset = "SSH-QSICKmanager-Linux.exe"
	managerUpdateURL   = "https://github.com/ZY-Zone/QSICK--QQ_NT-Bridge/releases/download/M1/SSH-QSICKmanager-Linux.exe"
	managerUpdateTag   = "M1"
	managerUpdateProxy = "https://v4.gh-proxy.org/"
)

type managerUpdateCache struct {
	checked     bool
	checking    bool
	hasUpdate   bool
	downloading bool
	latest      string
	tag         string
	assetURL    string
	downloaded  string
	err         string
}

func managerFileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (l *Launcher) managerSelfHash() (string, error) {
	l.managerHashOnce.Do(func() {
		path, err := os.Executable()
		if err != nil {
			l.managerHashErr = fmt.Errorf("读取启动器路径失败：%w", err)
			return
		}
		l.managerHash, l.managerHashErr = managerFileSHA256(path)
	})
	return l.managerHash, l.managerHashErr
}

func (l *Launcher) managerUpdateInfo() ManagerUpdateInfo {
	current, hashErr := l.managerSelfHash()
	l.mu.Lock()
	cache := l.managerUpdate
	l.mu.Unlock()
	out := ManagerUpdateInfo{
		CurrentSHA256:  strings.ToLower(current),
		LatestSHA256:   strings.ToLower(cache.latest),
		Tag:            cache.tag,
		Checked:        cache.checked,
		Checking:       cache.checking,
		HasUpdate:      cache.hasUpdate,
		Downloading:    cache.downloading,
		DownloadedPath: cache.downloaded,
		Error:          cache.err,
	}
	if hashErr != nil && out.Error == "" {
		out.Error = hashErr.Error()
	}
	return out
}

// CheckManagerUpdate downloads the published manager asset once to compare its
// SHA-256 with the running executable. This intentionally reuses the manager
// self-update model from QSICK-Manager, only the asset name changed.
func (l *Launcher) CheckManagerUpdate() string {
	l.mu.Lock()
	if l.managerUpdate.checking {
		l.mu.Unlock()
		return "checking"
	}
	l.managerUpdate.checking = true
	l.managerUpdate.err = ""
	l.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		tmp, err := os.CreateTemp("", "ssh-qsick-manager-digest-*.exe")
		if err != nil {
			l.finishManagerCheck("", "", err)
			return
		}
		name := tmp.Name()
		tmp.Close()
		defer os.Remove(name)
		if err := downloadManagerAsset(ctx, managerUpdateURL, name); err != nil {
			l.finishManagerCheck("", "", err)
			return
		}
		latest, err := managerFileSHA256(name)
		if err != nil {
			l.finishManagerCheck("", "", err)
			return
		}
		current, err := l.managerSelfHash()
		if err != nil {
			l.finishManagerCheck(latest, "", err)
			return
		}
		l.finishManagerCheck(latest, current, nil)
	}()
	return "started"
}

func (l *Launcher) finishManagerCheck(latest, current string, err error) {
	l.mu.Lock()
	l.managerUpdate.checking = false
	l.managerUpdate.checked = err == nil
	l.managerUpdate.latest = latest
	l.managerUpdate.tag = managerUpdateTag
	l.managerUpdate.assetURL = managerUpdateURL
	l.managerUpdate.hasUpdate = err == nil && latest != "" && !strings.EqualFold(latest, current)
	if err != nil {
		l.managerUpdate.err = err.Error()
	}
	l.mu.Unlock()
	if err != nil {
		l.progress.setError("manager-update", err)
		l.progress.logf("检查启动器更新失败：%v", err)
	} else {
		l.progress.logf("启动器最新版本：%s", managerUpdateTag)
	}
}

func (l *Launcher) DownloadManagerUpdate() string {
	l.mu.Lock()
	if l.managerUpdate.downloading {
		l.mu.Unlock()
		return "downloading"
	}
	if !l.managerUpdate.checked || l.managerUpdate.assetURL == "" {
		l.mu.Unlock()
		return "not-checked"
	}
	url := l.managerUpdate.assetURL
	l.managerUpdate.downloading = true
	l.managerUpdate.err = ""
	l.mu.Unlock()

	go func() {
		dir := l.DownloadDir()
		if dir == "" {
			l.finishManagerDownload("", errors.New("无法确定下载目录"))
			return
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			l.finishManagerDownload("", err)
			return
		}
		target := uniqueManagerDownloadPath(dir, managerUpdateAsset)
		l.progress.set("manager-update", "下载启动器", "连接 GitHub", 0, 0, true)
		if err := downloadManagerAsset(context.Background(), url, target); err != nil {
			l.finishManagerDownload("", err)
			return
		}
		l.finishManagerDownload(target, nil)
		mygo.Shell.ShowItemInFolder(target)
	}()
	return "started"
}

func (l *Launcher) finishManagerDownload(path string, err error) {
	l.mu.Lock()
	l.managerUpdate.downloading = false
	if err == nil {
		l.managerUpdate.downloaded = path
		l.managerUpdate.err = ""
	} else {
		l.managerUpdate.err = err.Error()
	}
	l.mu.Unlock()
	if err != nil {
		l.progress.setError("manager-update", err)
		l.progress.logf("下载启动器失败：%v", err)
	} else {
		l.progress.finish("启动器已下载")
	}
}

func uniqueManagerDownloadPath(dir, name string) string {
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); errors.Is(err, os.ErrNotExist) {
		return target
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	ext := filepath.Ext(name)
	stamp := time.Now().Format("20060102-150405")
	return filepath.Join(dir, base+"-"+stamp+ext)
}

func downloadManagerAsset(ctx context.Context, url, target string) error {
	var firstErr error
	for _, candidate := range []string{url, managerUpdateProxy + url} {
		if err := downloadManagerAssetOnce(ctx, candidate, target); err == nil {
			return nil
		} else if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func downloadManagerAssetOnce(ctx context.Context, url, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "SSH-QSICKmanager")
	client := &http.Client{Timeout: 3 * time.Minute}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载启动器失败：HTTP %d", response.StatusCode)
	}
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer file.Close()
	written, err := io.Copy(file, response.Body)
	if err != nil {
		return err
	}
	if written == 0 {
		return errors.New("下载启动器失败：文件为空")
	}
	return nil
}
