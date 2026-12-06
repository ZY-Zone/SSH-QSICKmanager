//go:build !windows

package main

// ensureElevated 在非 Windows 上是空操作：那边没有 UAC。
func ensureElevated() bool { return false }
