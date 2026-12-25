# SSH-QSICKmanager

SSH-QSICKmanager 是 QSICKmanager 的 SSH 版本：界面仍由 [mygo](https://github.com/egoist/mygo)
渲染，但所有环境检查、安装和启动命令都在 Linux 服务器上执行，而不是在 Windows 本机执行。

## 与 QSICKmanager 的区别

- 数据目录：`%AppData%\SSH-QSICKmanager`，与 `QSICK-Manager` 不冲突。
- 第一道向导：检查已保存的服务器配置，并实际建立 SSH 连接；没有配置或连不上时显示连接表单。
- 连接方式：密码或私钥文件；密码可选择记住（DPAPI 加密），默认不记住。
- 长连接：SSH 客户端保持常驻，15 秒心跳；命令复用同一个 SSH 连接。
- WebUI：直接访问 `http://<SSH 连接地址>:<qsick.json 的 webui.port>/`，不走 SSH 转发；
  自检最后一步会在服务器上没有 `qsick.json` 时按 QSICK 默认 dataclass 生成一份，或者
  在已有配置里只把 `webui.host` 改为 `0.0.0.0`（其他字段保持不变）。
- 远程环境：自动识别 Debian/Ubuntu、RHEL 系、Arch、SUSE、Alpine 等包管理器，安装 uv、
  Node.js、Xvfb、ffmpeg、git、screen、dpkg/binutils，以及 LinuxQQ 所需的 GTK/NSS/X11
  系统运行库（如 `libgtk-3-0`）；QSICK 源码放在服务器的 `~/QSICK`。
- 启动：在服务器上通过 GNU `screen` 会话 `qsick-manager` 执行 `start.sh`。关闭
  SSH-QSICKmanager 不会停止服务器上的 QSICK；只有显式的“停止 QSICK”按钮才会
  `screen -S qsick-manager -X quit`。
- 启动模式：设置 `startup_mode` 支持 `normal`（常规模式）与 `signature`（签名模式）。
  旧配置没有该键时，主窗口创建前、自检流程 `Ready()`/`Check()` 之前会弹出独立的小窗口
  要求选择二选一；选完立即保存，之后才按所选模式自检（签名模式跳过 QQ/pipe），轮询
  不重复提示；模式未知时自动启动和托盘“启动 QSICK”都不会启动。
  签名模式在 screen 里的启动命令末尾追加 `--signature`，并跳过 LinuxQQ 客户端检查、
  运行时下载、LinuxQQ 所需的 GTK/NSS/X11 系统运行库安装和快速接入的 Pipe 会话扫描；
  服务器上的其余步骤保持不变。
  重启（以及每次启动）都会重新读取磁盘上的 `startup_mode`，沿用同一个模式。
- 构建产物：`build/SSH-QSICKmanager-Linux.exe`，仍是单个 GUI 子系统 exe。

## 连接服务器

首次启动时填写：

```text
认证方式：密码 / 秘钥
密码：      仅勾选“记住密码”时保存（DPAPI 加密）
私钥：      Windows 文件选择器
目标：      用户名 @ IP/域名
```

连接成功后才进入原有的 uv / Python / QSICK / QQ 客户端 / 更新 / 依赖检查流程。
如果已有配置但连接失败，会重新显示这个连接表单。

## 构建

```powershell
.\build.ps1
go build ./...
```

`build.ps1` 会停掉正在运行的 SSH-QSICKmanager，构建到临时文件，再替换
`build\SSH-QSICKmanager-Linux.exe`。

## 注意

- SSH 主机密钥目前采用首次连接直接接受的方式；目标服务器由用户手动填写。
- 远程安装依赖可能需要 `sudo` 权限；脚本会优先使用 `sudo -n`，没有免密 sudo 时会明确报错。
- Manager 自身的在线更新、下载历史等本地功能在 SSH 版中暂未启用。
