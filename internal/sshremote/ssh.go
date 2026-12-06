// Package sshremote is a small persistent SSH client used by SSH-QSICKmanager.
//
// The connection is intentionally long-lived: commands, keepalive probes and the
// WebUI port forward all share one *ssh.Client. A new command opens only a new
// session channel, not a new TCP/SSH handshake.
package sshremote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type Config struct {
	Host     string
	Port     int
	User     string
	Auth     string // password | key
	Password string
	KeyPath  string
}

type Probe struct {
	Home       string
	OSName     string
	DistroID   string
	DistroLike string
	Kernel     string
	Arch       string
	PackageMgr string
}

type Client struct {
	mu          sync.RWMutex
	cfg         Config
	client      *ssh.Client
	lastErr     error
	connectedAt int64
	probe       Probe
}

func New(cfg Config) *Client { return &Client{cfg: cfg} }

func (c *Client) UpdateConfig(cfg Config) {
	c.mu.Lock()
	c.cfg = cfg
	c.mu.Unlock()
}

func (c *Client) Config() Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

func (c *Client) Connected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.client != nil
}

func (c *Client) LastError() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.lastErr
}

func (c *Client) ConnectedAt() int64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connectedAt
}

func (c *Client) Probe() Probe {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.probe
}

func (c *Client) Connect(ctx context.Context) error {
	cfg := c.Config()
	if strings.TrimSpace(cfg.Host) == "" || strings.TrimSpace(cfg.User) == "" {
		return errors.New("服务器地址和用户名不能为空")
	}
	if cfg.Port <= 0 {
		cfg.Port = 22
	}
	auths := []ssh.AuthMethod{}
	switch cfg.Auth {
	case "password":
		if cfg.Password == "" {
			return errors.New("请输入 SSH 密码")
		}
		auths = append(auths, ssh.Password(cfg.Password))
	case "key":
		if cfg.KeyPath == "" {
			return errors.New("请选择 SSH 私钥文件")
		}
		key, err := os.ReadFile(cfg.KeyPath)
		if err != nil {
			return fmt.Errorf("读取私钥失败: %w", err)
		}
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return fmt.Errorf("解析私钥失败（不支持带口令的私钥）: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	default:
		return errors.New("未知 SSH 认证方式")
	}
	host := cfg.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	}
	clientConfig := &ssh.ClientConfig{
		User: cfg.User,
		Auth: auths,
		// SSH-QSICKmanager stores a target chosen by the operator, not an
		// arbitrary URL. Accepting the host key here mirrors the first-connect
		// experience of common SSH clients; there is no known_hosts prompt in
		// the native wizard yet.
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         15 * time.Second,
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		c.setError(err)
		return fmt.Errorf("无法连接 %s: %w", host, err)
	}
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, host, clientConfig)
	if err != nil {
		_ = conn.Close()
		c.setError(err)
		return fmt.Errorf("SSH 握手失败: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(sshConn, chans, reqs)
	c.mu.Lock()
	if c.client != nil {
		_ = c.client.Close()
	}
	c.client = client
	c.lastErr = nil
	c.connectedAt = time.Now().Unix()
	c.mu.Unlock()
	probe, err := c.readProbe(ctx)
	if err != nil {
		c.mu.Lock()
		c.lastErr = err
		c.mu.Unlock()
		return fmt.Errorf("SSH 已连接，但无法读取服务器信息: %w", err)
	}
	c.mu.Lock()
	c.probe = probe
	c.mu.Unlock()
	return nil
}

func (c *Client) setError(err error) {
	c.mu.Lock()
	c.lastErr = err
	c.client = nil
	c.mu.Unlock()
}

func (c *Client) Close() {
	c.mu.Lock()
	client := c.client
	c.client = nil
	c.mu.Unlock()
	if client != nil {
		_ = client.Close()
	}
}

func (c *Client) Keepalive(ctx context.Context, interval time.Duration, onLost func(error)) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			client := c.current()
			if client == nil {
				continue
			}
			if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
				failures++
				if failures >= 2 {
					c.setError(err)
					_ = client.Close()
					if onLost != nil {
						onLost(err)
					}
					return
				}
				continue
			}
			failures = 0
		}
	}
}

func (c *Client) current() *ssh.Client {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.client
}

func (c *Client) Dial(network, address string) (net.Conn, error) {
	client := c.current()
	if client == nil {
		return nil, errors.New("SSH 连接已断开")
	}
	return client.Dial(network, address)
}

func (c *Client) Run(ctx context.Context, script string) (string, error) {
	client := c.current()
	if client == nil {
		return "", errors.New("SSH 连接已断开")
	}
	session, err := client.NewSession()
	if err != nil {
		c.setError(err)
		return "", fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	defer session.Close()
	command := "sh -lc " + shellQuote(script)
	done := make(chan struct {
		out []byte
		err error
	}, 1)
	go func() {
		out, err := session.CombinedOutput(command)
		done <- struct {
			out []byte
			err error
		}{out, err}
	}()
	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGTERM)
		_ = session.Close()
		return "", ctx.Err()
	case result := <-done:
		output := strings.TrimSpace(string(result.out))
		if len(output) > 200_000 {
			output = output[len(output)-200_000:]
		}
		if result.err != nil {
			return output, fmt.Errorf("%v: %s", result.err, output)
		}
		return output, nil
	}
}

func (c *Client) Stream(ctx context.Context, script string, sink func(string)) error {
	client := c.current()
	if client == nil {
		return errors.New("SSH 连接已断开")
	}
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := session.StderrPipe()
	if err != nil {
		return err
	}
	command := "sh -lc " + shellQuote(script)
	if err := session.Start(command); err != nil {
		return err
	}
	done := make(chan struct{}, 2)
	read := func(r io.Reader) {
		buf := make([]byte, 4096)
		var partial strings.Builder
		for {
			n, err := r.Read(buf)
			if n > 0 {
				partial.Write(buf[:n])
				for {
					text := partial.String()
					index := strings.IndexByte(text, '\n')
					if index < 0 {
						break
					}
					line := strings.TrimRight(text[:index], "\r")
					partial.Reset()
					partial.WriteString(text[index+1:])
					if sink != nil && line != "" {
						sink(line)
					}
				}
			}
			if err != nil {
				if partial.Len() > 0 && sink != nil {
					sink(strings.TrimRight(partial.String(), "\r"))
				}
				done <- struct{}{}
				return
			}
		}
	}
	go read(stdout)
	go read(stderr)
	err = session.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func (c *Client) readProbe(ctx context.Context) (Probe, error) {
	script := `printf 'HOME=%s\n' "$HOME"
printf 'OSNAME='; (. /etc/os-release 2>/dev/null && printf '%s' "${PRETTY_NAME:-${NAME:-Linux}}") || printf 'Linux'; printf '\n'
printf 'ID='; (. /etc/os-release 2>/dev/null && printf '%s' "$ID") || true; printf '\n'
printf 'LIKE='; (. /etc/os-release 2>/dev/null && printf '%s' "$ID_LIKE") || true; printf '\n'
printf 'KERNEL='; uname -srm; printf '\n'
printf 'ARCH='; uname -m; printf '\n'
if command -v apt-get >/dev/null 2>&1; then echo 'PKG=apt'; elif command -v dnf >/dev/null 2>&1; then echo 'PKG=dnf'; elif command -v yum >/dev/null 2>&1; then echo 'PKG=yum'; elif command -v pacman >/dev/null 2>&1; then echo 'PKG=pacman'; elif command -v zypper >/dev/null 2>&1; then echo 'PKG=zypper'; elif command -v apk >/dev/null 2>&1; then echo 'PKG=apk'; else echo 'PKG=unknown'; fi`
	output, err := c.Run(ctx, script)
	if err != nil {
		return Probe{}, err
	}
	var probe Probe
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "HOME":
			probe.Home = strings.TrimSpace(value)
		case "OSNAME":
			probe.OSName = strings.TrimSpace(value)
		case "ID":
			probe.DistroID = strings.TrimSpace(value)
		case "LIKE":
			probe.DistroLike = strings.TrimSpace(value)
		case "KERNEL":
			probe.Kernel = strings.TrimSpace(value)
		case "ARCH":
			probe.Arch = strings.TrimSpace(value)
		case "PKG":
			probe.PackageMgr = strings.TrimSpace(value)
		}
	}
	if probe.Home == "" {
		probe.Home = "/root"
	}
	return probe, nil
}

func (c *Client) Reconnect(ctx context.Context) error {
	c.Close()
	c.UpdateConfig(c.Config())
	return c.Connect(ctx)
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
