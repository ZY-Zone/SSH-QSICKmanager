package launcher

import (
	"log"

	"github.com/egoist/mygo"
)

// startupModeChooser is the small startup dialog. It is a variable so tests
// can exercise the gate without opening a native window.
var startupModeChooser = func() (string, bool) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageQuestion,
		Title:   "选择 QSICK 启动模式",
		Message: "请选择 QSICK 的启动模式",
		Detail: "常规模式使用 QQ 客户端并检查 QQ/pipe；签名模式不依赖 QQ 客户端和 pipe，" +
			"启动 QSICK 时追加 --signature。之后可在启动器设置中更改。",
		Buttons:       []string{"常规模式", "签名模式"},
		DefaultButton: 0,
		CancelButton:  -1,
	})
	if err != nil {
		log.Printf("选择启动模式失败：%v", err)
		return "", false
	}
	switch result.Button {
	case 0:
		return StartupModeNormal, true
	case 1:
		return StartupModeSignature, true
	default:
		return "", false
	}
}

// EnsureStartupModeSelected resolves the startup mode before any self-check.
//
// The mode changes which checks apply (signature mode skips the QQ/pipe
// runtime node), so the manager must show the selector before calling
// Ready()/Check(). Returning false means the user dismissed the selector and
// the manager should exit without starting a check under the wrong mode.
func (l *Launcher) EnsureStartupModeSelected() bool {
	if l.StartupModeKnown() {
		return true
	}
	for {
		mode, ok := startupModeChooser()
		if !ok {
			log.Printf("尚未选择启动模式，退出启动器")
			return false
		}
		if !validStartupMode(mode) {
			continue
		}
		if err := l.SetStartupMode(mode); err != nil {
			log.Printf("保存启动模式失败：%v", err)
			mygo.Dialog.Error("保存启动模式失败", err.Error())
			continue
		}
		return true
	}
}
