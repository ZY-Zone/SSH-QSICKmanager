//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// QSICK 的注入链路需要管理员权限；启动器在非管理员下运行时，WebView2 与注入都会
// 受限（黑窗、拒绝访问）。所以启动时主动要一次 UAC：已经提权就直接继续，没提权就
// 用 "runas" 重新拉起自己，然后当前进程退出。
//
// 用户取消 UAC 时保持原样继续跑（记日志），不把启动器锁死。

var (
	modShell32              = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW       = modShell32.NewProc("ShellExecuteW")
	modAdvapi32             = syscall.NewLazyDLL("advapi32.dll")
	procOpenProcessToken    = modAdvapi32.NewProc("OpenProcessToken")
	procGetTokenInformation = modAdvapi32.NewProc("GetTokenInformation")
	procGetCurrentProcess   = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentProcess")
)

const (
	tokenQuery     = 0x0008
	tokenElevation = 20
	swShownormal   = 1
)

type tokenElevationInfo struct {
	TokenIsElevated uint32
}

// isElevated 报告当前进程是否已是管理员。
func isElevated() bool {
	process, _, _ := procGetCurrentProcess.Call()
	var token syscall.Handle
	ok, _, _ := procOpenProcessToken.Call(process, tokenQuery, uintptr(unsafe.Pointer(&token)))
	if ok == 0 {
		return false
	}
	defer syscall.CloseHandle(token)
	var info tokenElevationInfo
	size := uint32(unsafe.Sizeof(info))
	ok, _, _ = procGetTokenInformation.Call(
		uintptr(token),
		tokenElevation,
		uintptr(unsafe.Pointer(&info)),
		uintptr(size),
		uintptr(unsafe.Pointer(&size)),
	)
	return ok != 0 && info.TokenIsElevated != 0
}

// ensureElevated 在需要时用 UAC 重新启动自己；返回 true 表示当前进程该退出了。
func ensureElevated() bool {
	if os.Getenv("QSICK_MANAGER_NO_ELEVATE") == "1" {
		log.Printf("跳过管理员提权（QSICK_MANAGER_NO_ELEVATE=1）")
		return false
	}
	if isElevated() {
		log.Printf("已以管理员身份运行")
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		log.Printf("无法获取自身路径，跳过提权：%v", err)
		return false
	}
	verb := syscall.StringToUTF16Ptr("runas")
	file := syscall.StringToUTF16Ptr(exe)
	dir := syscall.StringToUTF16Ptr(filepath.Dir(exe))
	result, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		uintptr(unsafe.Pointer(dir)),
		swShownormal,
	)
	if result <= 32 {
		// 32 = ERROR_FILE_NOT_FOUND 之类；常见是用户在 UAC 上点了"否"。
		log.Printf("请求管理员权限失败（ShellExecute=%d），继续以普通权限运行", result)
		return false
	}
	log.Printf("已请求管理员权限，交给新进程继续运行")
	return true
}
