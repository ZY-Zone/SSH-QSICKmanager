package main

import (
	"embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/ZY-Zone/SSH-QSICK-Manager/internal/launcher"
)

//go:embed ui/index.html ui/setup.html ui/style.css ui/app.js ui/setup.js ui/ui-kit.js assets/qsick.png
var ui embed.FS

var (
	app      *launcher.Launcher
	baseURL  string
	mainWin  *mygo.Window
	setupWin *mygo.Window
	tray     *mygo.Tray
	// quitting 为真时窗口关闭就是真退出（托盘的「退出」会先置它）。
	quitting atomic.Bool
	// closingSetup 为真表示向导是"流程完成后被程序关掉"的，不该触发退出。
	closingSetup atomic.Bool
)

// UI 是给页面用的窗口切换：安装向导完成后关掉小窗、显示主窗。
type UI struct{}

// Finish 关闭向导并显示主窗口（安装/检查完成时由 /setup 页面调用）。
func (UI) Finish() {
	// 先显示主窗口、再关向导：反过来的话，向导一关就短暂没有可见窗口，
	// mygo 会把"最后一个窗口关闭"当成退出（实测进程直接结束，托盘也没来得及注册）。
	showMain()
	if setupWin != nil {
		// 这是程序自己关窗口：不能让它走"点 X = 退出启动器"那条分支。
		closingSetup.Store(true)
		setupWin.Close()
		closingSetup.Store(false)
		setupWin = nil
	}
}

// ShowSetup 重新打开安装向导（主界面上的「重新检查」用它）。
func (UI) ShowSetup() {
	showSetupWindow()
}

// Quit 退出启动器。
func (UI) Quit() { quitApp() }

// quitApp 走 mygo 的正常退出流程（关窗口、触发退出事件）。
//
// mygo 的 Quit 是 post 到主线程执行的，所以在任何线程调都行；这里额外留一条
// 兜底：若 5 秒后进程还在（事件循环被卡住、或窗口关闭没触发退出），直接 Exit。
func quitApp() {
	if quitting.Swap(true) {
		return // 已经在退出了，别重复触发
	}
	log.Printf("正在退出启动器")
	// 先停下启动器拉起的 QSICK：Job Object 能兜底，正常路径也别让它变孤儿。
	app.StopOwned()
	go mygo.App.Quit()
	go func() {
		time.Sleep(2500 * time.Millisecond)
		log.Printf("退出超时，强制结束进程")
		app.StopOwned()
		mygo.App.Exit(0)
	}()
}

// showMain 把主窗口带到前台；没有主窗口时退回到向导。
func showMain() {
	if mainWin == nil {
		return
	}
	// 主窗口第一次露面 = 自检流程结束；此时才挂托盘。
	ensureTray()
	mainWin.Show()
	mainWin.Focus()
}

// windowIcon 返回窗口/托盘用的图标（从 QSICK.exe 提取的 png）。
func windowIcon() []byte {
	if icon, err := ui.ReadFile("assets/qsick.png"); err == nil {
		return icon
	}
	return nil
}

// ensureTray 注册托盘图标与菜单（幂等）。
//
// 只在自检流程结束、主窗口真正显示时才注册：还在向导阶段就挂一个"常驻图标"，
// 用户会以为启动器已经就绪，点开却只有半个流程。
// 托盘是常驻入口：主窗口点 X 只是隐藏（见 mainWin.OnClose），要真正退出得走菜单的「退出」。
func ensureTray() {
	if tray != nil {
		return
	}
	icon := windowIcon()
	if len(icon) == 0 {
		log.Printf("托盘图标读取失败")
		return
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "显示主窗口", Click: func(*mygo.MenuItem, *mygo.Window) { showMain() }},
		mygo.Separator(),
		{
			Label: "启动 QSICK",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if _, err := app.Start(); err != nil {
					log.Printf("托盘启动 QSICK 失败：%v", err)
					if errors.Is(err, launcher.ErrStartupModeRequired) {
						// 模式未选：把主窗口叫出来并让它弹出选择提示。
						showMain()
						if mainWin != nil {
							if _, evalErr := mainWin.Page().Eval("window.promptStartupMode && window.promptStartupMode()"); evalErr != nil {
								log.Printf("提示选择启动模式失败：%v", evalErr)
							}
						}
					}
					return
				}
				showMain()
			},
		},
		{
			Label: "停止 QSICK",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if err := app.Stop(); err != nil {
					log.Printf("托盘停止 QSICK 失败：%v", err)
				}
			},
		},
		mygo.Separator(),
		{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { quitApp() }},
	})
	created, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "manager",
		Icon:    icon,
		ToolTip: "SSH-QSICK 启动器",
		Menu:    menu,
	})
	if err != nil {
		// 托盘不是必需品：注册失败也要能继续用窗口。
		log.Printf("注册托盘失败：%v", err)
		return
	}
	tray = created
	// 左键点托盘 = 把主界面叫出来（和菜单第一项一致）。
	tray.OnClick(func() { showMain() })
	log.Printf("托盘已注册")
}

func showSetupWindow() {
	if baseURL == "" {
		return
	}
	if setupWin != nil {
		setupWin.Show()
		setupWin.Focus()
		return
	}
	setupWin = mygo.NewWindow(mygo.WindowOptions{
		Title:           "SSH-QSICK 连接与安装向导",
		URL:             baseURL + "/setup",
		Width:           820,
		Height:          760,
		MinWidth:        760,
		MinHeight:       720,
		BackgroundColor: "light-dark(#eef3ff, #0a1024)",
		// 自绘标题栏：原生边框在这个界面上很突兀，页面用 --app-region: drag 自己画
		Frameless: true,
		StateKey:  "manager-setup",
	})
	if app != nil {
		launcher.AttachDownloads(app, setupWin.Page())
	}
	attachChineseContextMenu(setupWin.Page())
	// 任务栏图标是逐窗口设置的：主窗口设了，向导窗口不设就只剩一个默认图标。
	if icon := windowIcon(); len(icon) > 0 {
		if err := setupWin.SetIcon(icon); err != nil {
			log.Printf("设置向导窗口图标失败：%v", err)
		}
	}

	// 显式 Show：窗口的 URL 在显示时才导航（主窗口也是 Hidden 再 Show 才加载的）。
	setupWin.Show()
	setupWin.Focus()

	// 向导点 X = 退出启动器（流程还没走完，收进托盘没有意义）。
	//
	// 这里**不** PreventDefault：让窗口正常关掉，再在 OnClosed 里退出。原因是主窗口
	// 虽然隐藏但仍是"活窗口"，mygo 不会因为向导关闭就结束进程——于是窗口没了、托盘
	// 还没注册，进程就变成一个看不见也关不掉的残留（实测就是这样）。
	// PreventDefault + 同事件里调 Quit 在个别时序下同样会留下进程，OnClosed 更稳。
	setupWin.OnClose(func(event *mygo.CloseEvent) {
		if quitting.Load() || closingSetup.Load() {
			return
		}
		log.Printf("向导窗口被关闭，退出启动器")
	})
	setupWin.OnClosed(func() {
		if quitting.Load() || closingSetup.Load() {
			return
		}
		quitApp()
	})
}

// setupLogging 把日志写到 %AppData%\SSH-QSICKmanager\logs\manager.log。
//
// 打包成 GUI 子系统后进程没有控制台，stderr 无处可去：没有这个文件，启动失败就是
// "双击没反应"，没法排查。保留最近几次启动的追加日志，不做轮转。
func setupLogging() {
	dir, err := os.UserConfigDir()
	if err != nil {
		return
	}
	logDir := filepath.Join(dir, "SSH-QSICKmanager", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(logDir, "manager.log"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(file)
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Printf("=== SSH-QSICK 启动器启动 pid=%d ===", os.Getpid())
}

// launchedByWindows 表示这次是登录时由 Run 键拉起的：只驻留托盘，不弹主窗口。
func launchedByWindows() bool {
	for _, arg := range os.Args[1:] {
		if arg == "--autostart" {
			return true
		}
	}
	return false
}

func main() {
	setupLogging()
	// QSICK 的注入需要管理员权限。没提权时先用 UAC 重新拉起自己，
	// 当前进程直接退出（不能再拿单实例锁，否则新进程会被自己拦住）。
	if ensureElevated() {
		return
	}
	// 已经有启动器在跑时静默退出：第二个实例不建窗口、不弹任何提示，
	// 只把命令行转交给第一个实例（它会把自己带到前台）。用户双击两次不该出现
	// 两份界面、两张托盘图标，也不该看到一个"已在运行"的对话框。
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		if setupWin != nil {
			setupWin.Show()
			setupWin.Focus()
			return
		}
		if mainWin != nil {
			mainWin.Show()
			mainWin.Focus()
		}
	})

	app = launcher.New()
	mygo.Bind(app)
	mygo.Bind(UI{})

	// 走正规退出（托盘退出、窗口关闭、Cmd+Q 之类）时也把拉起的 QSICK 带走。
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		app.StopOwned()
	})

	server, err := startUIServer(ui)
	if err != nil {
		log.Fatal(err)
	}
	baseURL = server

	mygo.App.WhenReady(func() {
		// 启动模式决定自检流程（签名模式跳过 QQ/pipe 检查），所以必须在
		// app.Ready()/Check() 之前解决；未配置时直接弹出独立的小窗口选择。
		if !app.EnsureStartupModeSelected() {
			quitApp()
			return
		}
		// 主窗口先建好但隐藏：向导完成后立刻显示，不需要再等页面加载。
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           "SSH-QSICK 启动器",
			URL:             baseURL + "/",
			Width:           1180,
			Height:          780,
			MinWidth:        980,
			MinHeight:       680,
			BackgroundColor: "light-dark(#eef3ff, #0a1024)",
			// 自绘标题栏（同向导窗口）
			Frameless: true,
			StateKey:  "manager-main",
			Hidden:    true,
		})
		if icon := windowIcon(); len(icon) > 0 {
			if err := mainWin.SetIcon(icon); err != nil {
				log.Printf("设置图标失败：%v", err)
			}
		}
		if app != nil {
			launcher.AttachDownloads(app, mainWin.Page())
		}
		attachChineseContextMenu(mainWin.Page())

		// 主窗口点 X = 收进托盘，不退出：启动器是常驻的管理入口，
		// 关掉窗口就把 QSICK 的启动/停止入口也一起丢了不合理。
		mainWin.OnClose(func(event *mygo.CloseEvent) {
			if quitting.Load() {
				return
			}
			event.PreventDefault()
			mainWin.Hide()
		})

		// 整条流程（Python → uv → QSICK → QQ 客户端 → 更新检查 → 依赖）都过了才进主界面；
		// 否则先走小窗向导，主窗口保持隐藏（托盘也要等主窗口出现才注册）。
		app.EnsureStartupRegistry()
		if app.Ready() {
			// 启动模式已在 WhenReady 开头的小窗口里解决，这里只需按
			// 是否登录自启决定静默驻留托盘还是显示主窗口。
			if launchedByWindows() {
				// 登录自启：不弹窗，托盘常驻，需要时再从托盘打开。
				ensureTray()
			} else {
				showMain()
			}
			app.MaybeAutoStartQSICK()
			return
		}
		showSetupWindow()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
