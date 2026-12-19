package launcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var announcementURL = "https://www.sickcc.online/qsickmanager/announcement"

// Announcement fetches the plain-text announcement shown on the overview page.
func (l *Launcher) Announcement() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, announcementURL, nil)
	if err != nil {
		return "", fmt.Errorf("公告请求无效：%w", err)
	}
	response, err := (&http.Client{Timeout: 8 * time.Second}).Do(request)
	if err != nil {
		return "", fmt.Errorf("获取公告失败：%w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取公告失败：HTTP %d", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 16<<10))
	if err != nil {
		return "", fmt.Errorf("读取公告失败：%w", err)
	}
	return strings.TrimSpace(string(body)), nil
}
