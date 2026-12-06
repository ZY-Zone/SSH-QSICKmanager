//go:build windows

package main

import "testing"

// TestEnsureElevatedHonoursBypassEnv 确认自动化测试不会弹 UAC。
func TestEnsureElevatedHonoursBypassEnv(t *testing.T) {
	t.Setenv("QSICK_MANAGER_NO_ELEVATE", "1")
	if ensureElevated() {
		t.Fatal("QSICK_MANAGER_NO_ELEVATE=1 时不该重新拉起自己")
	}
}

// TestIsElevatedReturnsBool 只是确认探测不 panic；结果取决于当前进程权限。
func TestIsElevatedReturnsBool(t *testing.T) {
	_ = isElevated()
}
