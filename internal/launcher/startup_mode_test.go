package launcher

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// useSSHSettingsFile redirects the SSH-QSICKmanager config directory to a temp
// dir and, when body is non-empty, writes settings.json there.
func useSSHSettingsFile(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	previous := configDirHook
	configDirHook = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configDirHook = previous })
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestStartupModePresenceComesFromRawJSON(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantMode    string
		wantPresent bool
	}{
		{"legacy without key", `{"install_dir":"/root/QSICK"}`, "", false},
		{"normal", `{"startup_mode":"normal"}`, StartupModeNormal, true},
		{"signature", `{"startup_mode":"signature"}`, StartupModeSignature, true},
		{"empty key", `{"startup_mode":""}`, "", true},
		{"bogus value", `{"startup_mode":"bogus"}`, "", true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			useSSHSettingsFile(t, testCase.body)
			settings := loadSettings()
			if settings.StartupMode != testCase.wantMode {
				t.Fatalf("StartupMode = %q, want %q", settings.StartupMode, testCase.wantMode)
			}
			if settings.startupModePresent != testCase.wantPresent {
				t.Fatalf("startupModePresent = %v, want %v", settings.startupModePresent, testCase.wantPresent)
			}
		})
	}
	if got := defaultSettings().StartupMode; got != "" {
		t.Fatalf("default settings must not pick a startup mode, got %q", got)
	}
}

func TestStartupModeOmittedUntilChosenThenSavedRoundtrip(t *testing.T) {
	dir := useSSHSettingsFile(t, "")
	path := filepath.Join(dir, "settings.json")
	launcher := &Launcher{settings: loadSettings(), progress: newProgressState()}
	if !launcher.StartupModeMissing() || launcher.StartupModeKnown() {
		t.Fatal("fresh settings should be missing/unknown")
	}

	// Saving unrelated settings before choosing must not add startup_mode.
	settings := launcher.settings
	settings.Theme = ThemeDark
	if err := launcher.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["startup_mode"]; ok {
		t.Fatalf("startup_mode must stay omitted before the user chooses: %s", data)
	}
	if !launcher.StartupModeMissing() {
		t.Fatal("saving unrelated settings must keep startup_mode missing")
	}

	if err := launcher.SetStartupMode(StartupModeSignature); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["startup_mode"]) != `"signature"` {
		t.Fatalf("startup_mode not persisted: %s", data)
	}
	reloaded := loadSettings()
	if reloaded.StartupMode != StartupModeSignature || !reloaded.startupModePresent {
		t.Fatalf("roundtrip failed: %+v", reloaded)
	}

	// The settings form sends the whole object. Omitting the mode or sending
	// an invalid one must preserve the already chosen mode.
	settings = launcher.settings
	settings.Theme = ThemeLight
	settings.StartupMode = ""
	if err := launcher.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if launcher.settings.StartupMode != StartupModeSignature {
		t.Fatalf("SaveSettings wiped startup mode: %q", launcher.settings.StartupMode)
	}
	settings = launcher.settings
	settings.StartupMode = "bogus"
	if err := launcher.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	if launcher.settings.StartupMode != StartupModeSignature {
		t.Fatalf("invalid form value wiped startup mode: %q", launcher.settings.StartupMode)
	}
	if got := loadSettings().StartupMode; got != StartupModeSignature {
		t.Fatalf("persisted mode = %q, want signature", got)
	}

	// Other save paths must preserve the mode too.
	if err := launcher.SetDir("/srv/QSICK"); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings().StartupMode; got != StartupModeSignature {
		t.Fatalf("SetDir wiped startup mode: %q", got)
	}
	if err := launcher.SetStartupOptions(false, false); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings().StartupMode; got != StartupModeSignature {
		t.Fatalf("SetStartupOptions wiped startup mode: %q", got)
	}
	if err := launcher.SetStartupMode("bogus"); err == nil {
		t.Fatal("invalid startup mode should be rejected")
	}
}

func TestStartupModeLaunchCommandAndScripts(t *testing.T) {
	normalCommand := `export PATH="$HOME/.local/bin:$PATH" && export PYTHONPATH="$PWD/src" && exec uv run --no-sync qsick`
	if got := remoteQSICKStartCommand(StartupModeNormal); got != normalCommand {
		t.Fatalf("normal start command changed: %q", got)
	}
	if got := remoteQSICKStartCommand(""); got != normalCommand {
		t.Fatalf("unknown mode must keep normal start command: %q", got)
	}
	signatureCommand := normalCommand + " --signature"
	if got := remoteQSICKStartCommand(StartupModeSignature); got != signatureCommand {
		t.Fatalf("signature start command = %q, want %q", got, signatureCommand)
	}

	normalStart := remoteStartScript("/root/QSICK", StartupModeNormal)
	if !strings.Contains(normalStart, "screen -L -dmS qsick-manager sh -lc '"+normalCommand+"'") {
		t.Fatalf("normal start script lost its exact launch command:\n%s", normalStart)
	}
	if !strings.Contains(normalStart, "qsick_linuxqq_install_deps") {
		t.Fatalf("normal start script should still check/install LinuxQQ deps:\n%s", normalStart)
	}
	if strings.Contains(normalStart, "--signature") {
		t.Fatalf("normal start script must not pass --signature:\n%s", normalStart)
	}

	signatureStart := remoteStartScript("/root/QSICK", StartupModeSignature)
	if !strings.Contains(signatureStart, "exec uv run --no-sync qsick --signature") {
		t.Fatalf("signature start script missing --signature:\n%s", signatureStart)
	}
	if strings.Contains(signatureStart, "qsick_linuxqq") {
		t.Fatalf("signature start script must skip LinuxQQ deps entirely:\n%s", signatureStart)
	}
	if strings.Contains(signatureStart, "%!") {
		t.Fatalf("start script has fmt artifacts:\n%s", signatureStart)
	}

	normalInstall := remoteInstallScript("/root/QSICK", "UV=1 ", StartupModeNormal)
	if !strings.Contains(normalInstall, "qsick_linuxqq_install_deps") ||
		!strings.Contains(normalInstall, "qsick_linuxqq_libs_missing") {
		t.Fatalf("normal install script should include LinuxQQ dependency setup:\n%s", normalInstall)
	}
	if !strings.Contains(normalInstall, "UV=1 uv sync") {
		t.Fatalf("normal install script lost uv sync:\n%s", normalInstall)
	}
	signatureInstall := remoteInstallScript("/root/QSICK", "UV=1 ", StartupModeSignature)
	if strings.Contains(signatureInstall, "qsick_linuxqq") {
		t.Fatalf("signature install script must skip LinuxQQ dependency setup:\n%s", signatureInstall)
	}
	if !strings.Contains(signatureInstall, "uv sync") || strings.Contains(signatureInstall, "%!") {
		t.Fatalf("signature install script broke formatting:\n%s", signatureInstall)
	}
	if linuxQQDepsPrelude(StartupModeSignature) != "" || linuxQQDepsInstallCall(StartupModeSignature) != "" {
		t.Fatal("signature mode must not emit LinuxQQ helper scripts")
	}
}

func TestSignatureModeRuntimeStepIsSatisfied(t *testing.T) {
	step := runtimeStep(remoteInfo{}, StartupModeSignature)
	if step.State != "ok" || !strings.Contains(step.Detail, "签名模式") || !strings.Contains(step.Detail, "跳过") {
		t.Fatalf("signature runtime step should be satisfied/skipped: %+v", step)
	}
	if step.Fix != "" {
		t.Fatalf("signature runtime step must not ask for a fix: %+v", step)
	}

	normal := runtimeStep(remoteInfo{}, StartupModeNormal)
	if normal.State != "fail" || normal.Fix != "runtime" {
		t.Fatalf("normal mode without LinuxQQ should still fail: %+v", normal)
	}
	libsMissing := runtimeStep(remoteInfo{RuntimeOK: true}, StartupModeNormal)
	if libsMissing.State != "fail" || libsMissing.Fix != "runtime" || !strings.Contains(libsMissing.Detail, "系统运行库") {
		t.Fatalf("missing LinuxQQ libs should still fail in normal mode: %+v", libsMissing)
	}
	ready := runtimeStep(remoteInfo{RuntimeOK: true, RuntimeLibsOK: true}, StartupModeNormal)
	if ready.State != "ok" {
		t.Fatalf("ready LinuxQQ should be ok in normal mode: %+v", ready)
	}
}

func TestSignatureModeSkipsRuntimeFetchAndPipeScan(t *testing.T) {
	launcher := &Launcher{
		settings: Settings{StartupMode: StartupModeSignature},
		progress: newProgressState(),
	}
	if got := launcher.FetchRuntime(); got != "skipped" {
		t.Fatalf("signature FetchRuntime = %q, want skipped", got)
	}
	if _, err := launcher.QuickConfigAccounts(); err == nil || !strings.Contains(err.Error(), "签名模式") {
		t.Fatalf("signature QuickConfigAccounts should skip pipe scan: %v", err)
	}
}

func TestAutoStartWaitsForKnownStartupMode(t *testing.T) {
	launcher := &Launcher{
		settings: Settings{AutoStartQSICK: true},
		progress: newProgressState(),
	}
	launcher.MaybeAutoStartQSICK()
	logs := strings.Join(launcher.Console(), "\n")
	if !strings.Contains(logs, "尚未选择启动模式") {
		t.Fatalf("auto-start should wait for a selected mode, logs: %q", logs)
	}
}

func TestRestartReReadsPersistedStartupMode(t *testing.T) {
	useSSHSettingsFile(t, `{"install_dir":"","startup_mode":"signature"}`)
	launcher := &Launcher{
		settings: Settings{StartupMode: StartupModeNormal},
		progress: newProgressState(),
	}
	// In-memory says normal, disk says signature. Restart must use the disk
	// value; with no remote install dir it fails on the directory, not the mode.
	if _, err := launcher.Restart(); errors.Is(err, ErrStartupModeRequired) {
		t.Fatalf("Restart ignored persisted signature mode: %v", err)
	}
	if launcher.settings.StartupMode != StartupModeSignature {
		t.Fatalf("Restart did not refresh mode from disk: %q", launcher.settings.StartupMode)
	}

	// Disk lacks the key while memory still says signature: restart must refuse
	// to launch until the user chooses.
	useSSHSettingsFile(t, `{"install_dir":""}`)
	launcher.settings.StartupMode = StartupModeSignature
	if _, err := launcher.Restart(); !errors.Is(err, ErrStartupModeRequired) {
		t.Fatalf("Restart launched without a persisted mode: %v", err)
	}
	if launcher.settings.StartupMode != "" {
		t.Fatalf("mode should be unknown after re-reading legacy settings: %q", launcher.settings.StartupMode)
	}
}

func TestEnsureStartupModeSelectedPromptsOnceAndPersists(t *testing.T) {
	dir := useSSHSettingsFile(t, `{"theme":"system"}`)
	path := filepath.Join(dir, "settings.json")
	launcher := &Launcher{settings: loadSettings(), progress: newProgressState()}
	previous := startupModeChooser
	calls := 0
	startupModeChooser = func() (string, bool) {
		calls++
		return StartupModeSignature, true
	}
	t.Cleanup(func() { startupModeChooser = previous })

	if !launcher.EnsureStartupModeSelected() {
		t.Fatal("selecting a mode should succeed")
	}
	if calls != 1 {
		t.Fatalf("startup selector called %d times, want 1", calls)
	}
	if launcher.settings.StartupMode != StartupModeSignature {
		t.Fatalf("selected mode not kept in memory: %q", launcher.settings.StartupMode)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["startup_mode"]) != `"signature"` {
		t.Fatalf("selected mode not persisted: %s", data)
	}
	if !launcher.EnsureStartupModeSelected() {
		t.Fatal("a known mode should need no prompt")
	}
	if calls != 1 {
		t.Fatalf("known mode prompted again, calls=%d", calls)
	}
}

func TestEnsureStartupModeSelectedCancelLeavesModeUnset(t *testing.T) {
	dir := useSSHSettingsFile(t, `{"theme":"system"}`)
	path := filepath.Join(dir, "settings.json")
	launcher := &Launcher{settings: loadSettings(), progress: newProgressState()}
	previous := startupModeChooser
	startupModeChooser = func() (string, bool) { return "", false }
	t.Cleanup(func() { startupModeChooser = previous })

	if launcher.EnsureStartupModeSelected() {
		t.Fatal("dismissing the selector must not report a selected mode")
	}
	if launcher.StartupModeKnown() {
		t.Fatalf("dismissing the selector changed the mode: %q", launcher.settings.StartupMode)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["startup_mode"]; ok {
		t.Fatalf("dismissing the selector persisted a mode: %s", data)
	}
}
