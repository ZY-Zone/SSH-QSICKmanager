package launcher

// linuxQQDepsShell is included in remote install/start scripts. LinuxQQ's
// package dependencies are not installed by extracting the .deb, so a minimal
// server without a desktop still needs the GTK/NSS/X11 libraries explicitly.
//
// The function returns 0 when at least one library is missing and 1 when every
// checked library/command is present. Keep this string free of '%' so it can
// be concatenated into scripts that are passed through fmt.Sprintf.
const linuxQQDepsShell = `
qsick_linuxqq_libs_missing() {
  if ! command -v ldconfig >/dev/null 2>&1; then
    return 0
  fi
  for lib in libgtk-3.so.0 libnotify.so.4 libnss3.so libXss.so.1 libXtst.so.6 libatspi.so.0 libuuid.so.1 libsecret-1.so.0 libgbm.so.1; do
    if ! ldconfig -p 2>/dev/null | grep -qF "$lib"; then
      return 0
    fi
  done
  command -v xdg-open >/dev/null 2>&1 || return 0
  return 1
}

qsick_linuxqq_install_deps() {
  if command -v apt-get >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then
      apt-get install -y libgtk-3-0 libnotify4 libnss3 libxss1 libxtst6 xdg-utils libatspi2.0-0 libuuid1 libsecret-1-0 libgbm1
    else
      sudo -n apt-get install -y libgtk-3-0 libnotify4 libnss3 libxss1 libxtst6 xdg-utils libatspi2.0-0 libuuid1 libsecret-1-0 libgbm1
    fi
  elif command -v dnf >/dev/null 2>&1 || command -v yum >/dev/null 2>&1; then
    pm=dnf
    command -v dnf >/dev/null 2>&1 || pm=yum
    if [ "$(id -u)" -eq 0 ]; then
      "$pm" install -y gtk3 libnotify nss libXScrnSaver libXtst xdg-utils at-spi2-atk libuuid libsecret mesa-libgbm
    else
      sudo -n "$pm" install -y gtk3 libnotify nss libXScrnSaver libXtst xdg-utils at-spi2-atk libuuid libsecret mesa-libgbm
    fi
  elif command -v pacman >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then
      pacman -Sy --noconfirm gtk3 libnotify nss libxss libxtst xdg-utils at-spi2-atk util-linux-libs libsecret mesa
    else
      sudo -n pacman -Sy --noconfirm gtk3 libnotify nss libxss libxtst xdg-utils at-spi2-atk util-linux-libs libsecret mesa
    fi
  elif command -v zypper >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then
      zypper --non-interactive install gtk3 libnotify4 mozilla-nss libXss1 libXtst6 xdg-utils at-spi2-atk1 libuuid1 libsecret-1-0 libgbm1
    else
      sudo -n zypper --non-interactive install gtk3 libnotify4 mozilla-nss libXss1 libXtst6 xdg-utils at-spi2-atk1 libuuid1 libsecret-1-0 libgbm1
    fi
  elif command -v apk >/dev/null 2>&1; then
    if [ "$(id -u)" -eq 0 ]; then
      apk add gtk+3.0 libnotify nss libxscrnsaver libxtst xdg-utils at-spi2-atk util-linux libsecret mesa-gbm
    else
      sudo -n apk add gtk+3.0 libnotify nss libxscrnsaver libxtst xdg-utils at-spi2-atk util-linux libsecret mesa-gbm
    fi
  else
    echo "LinuxQQ runtime libraries are missing and this distribution is not supported automatically" >&2
    return 1
  fi
}
`

// linuxQQDepsPrelude returns the shell helper definitions to prepend to a
// remote script. Signature mode does not touch LinuxQQ at all, so it gets no
// helper definitions and no dependency-install call.
func linuxQQDepsPrelude(startupMode string) string {
	if startupMode == StartupModeSignature {
		return ""
	}
	return linuxQQDepsShell
}

// linuxQQDepsInstallCall returns the snippet that installs missing LinuxQQ
// GTK/NSS/X11 libraries. It is empty in signature mode.
func linuxQQDepsInstallCall(startupMode string) string {
	if startupMode == StartupModeSignature {
		return ""
	}
	return "if qsick_linuxqq_libs_missing; then\n  qsick_linuxqq_install_deps\nfi\n"
}
