package main

// Android side setup. The package ships the companion app as a plain file
// (/usr/share/sfbridge/sfbridge.apk) and this service installs it into App
// Support itself, because App Support may not be running when the package
// is installed, and an OS update can reset App Support.
//
// Every 30 s it asks systemd whether App Support is running (cheap). Once
// Android has finished booting, and then every few minutes, it checks that
// org.sfbridge is installed at least at the shipped version (versionCode in
// /usr/share/sfbridge/apk-version), may post notifications and is on the
// battery (deviceidle) whitelist, and fixes whatever is missing: apkd-install
// for a missing or older app, pm grant, cmd deviceidle whitelist. Problems
// are logged once, not on every check.

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	androidPkg     = "org.sfbridge"
	apkFile        = "/usr/share/sfbridge/sfbridge.apk"
	apkVersionFile = "/usr/share/sfbridge/apk-version"
	apkdInstall    = "/usr/bin/apkd-install"
	appsupportUnit = "appsupport@defaultuser.service"
	notifPerm      = "android.permission.POST_NOTIFICATIONS"

	androidPoll  = 30 * time.Second // App Support running? Android booted?
	androidCheck = 5 * time.Minute  // re-check once everything is set up
	androidRetry = time.Minute      // after a failed check
)

type androidSetup struct {
	gaveUp  int    // shipped versionCode whose install did not take; -1 for none
	lastMsg string // last message logged, so a repeating one is logged once
}

func runAndroidSetup() {
	a := &androidSetup{gaveUp: -1}
	wasActive := false
	var next time.Time
	for {
		active := appsupportActive()
		if active && !wasActive {
			// App Support (re)started: check as soon as Android has booted,
			// and give an install that failed before another chance
			next = time.Time{}
			a.gaveUp = -1
		}
		wasActive = active
		if active && !time.Now().Before(next) {
			next = time.Now().Add(a.ensure())
		}
		time.Sleep(androidPoll)
	}
}

// ensure checks and fixes the Android side once and returns the time until
// the next check.
func (a *androidSetup) ensure() time.Duration {
	if out, err := attachRun(10*time.Second, "getprop", "sys.boot_completed"); err != nil || strings.TrimSpace(out) != "1" {
		return androidPoll // Android is still starting
	}
	want := shippedVersion()
	st, err := packageState()
	if err != nil {
		a.note("android: cannot read the state of %s: %v", androidPkg, err)
		return androidRetry
	}
	if !st.installed || st.version < want {
		if a.gaveUp == want {
			return androidCheck
		}
		if _, err := os.Stat(apkFile); err != nil {
			a.note("android: %s is not installed and %v", androidPkg, err)
			return androidCheck
		}
		log.Printf("android: installing %s (installed %d, shipped %d)", androidPkg, st.version, want)
		if err := installAPK(); err != nil {
			a.note("android: apkd-install: %v", err)
		}
		st, err = waitInstalled(want)
		if err != nil || !st.installed || st.version < want {
			a.gaveUp = want
			a.note("android: installing %s did not take (installed %d, shipped %d); not retried until App Support restarts",
				androidPkg, st.version, want)
			return androidCheck
		}
	}
	if !st.notifGranted {
		if _, err := attachRun(20*time.Second, "pm", "grant", androidPkg, notifPerm); err != nil {
			a.note("android: granting the notification permission: %v", err)
			return androidRetry
		}
		log.Printf("android: notification permission granted")
	}
	// App Support refuses broadcasts to apps that are not on the battery whitelist
	if !whitelisted() {
		if _, err := attachRun(20*time.Second, "cmd", "deviceidle", "whitelist", "+"+androidPkg); err != nil {
			a.note("android: adding %s to the battery whitelist: %v", androidPkg, err)
			return androidRetry
		}
		log.Printf("android: added %s to the battery whitelist", androidPkg)
	}
	a.note("android: %s %d is installed and set up", androidPkg, st.version)
	return androidCheck
}

func (a *androidSetup) note(format string, args ...any) {
	m := fmt.Sprintf(format, args...)
	if m != a.lastMsg {
		log.Print(m)
		a.lastMsg = m
	}
}

func appsupportActive() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", appsupportUnit).Run() == nil
}

// attachRun runs a command inside App Support and returns its output.
func attachRun(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, attach, args...).CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %v: %s", args[0], err, firstLine(string(out)))
	}
	return string(out), nil
}

// shippedVersion is the versionCode of the packaged APK, or 0 when unknown
// (then the app is only installed when it is missing).
func shippedVersion() int {
	b, err := os.ReadFile(apkVersionFile)
	if err != nil {
		return 0
	}
	v, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return v
}

type pkgState struct {
	installed    bool
	version      int
	notifGranted bool
}

func packageState() (pkgState, error) {
	var st pkgState
	out, err := attachRun(20*time.Second, "dumpsys", "package", androidPkg)
	if err != nil {
		return st, err
	}
	i := strings.Index(out, "Package ["+androidPkg+"]")
	if i < 0 {
		return st, nil
	}
	st.installed = true
	if j := strings.Index(out[i:], "versionCode="); j >= 0 {
		f := strings.Fields(out[i+j+len("versionCode="):])
		if len(f) > 0 {
			st.version, _ = strconv.Atoi(f[0])
		}
	}
	st.notifGranted = strings.Contains(out, notifPerm+": granted=true")
	return st, nil
}

// waitInstalled polls for up to 30 s until the app is installed at least at
// version want.
func waitInstalled(want int) (pkgState, error) {
	var st pkgState
	var err error
	for i := 0; i < 10; i++ {
		time.Sleep(3 * time.Second)
		st, err = packageState()
		if err == nil && st.installed && st.version >= want {
			break
		}
	}
	return st, err
}

func whitelisted() bool {
	out, err := attachRun(20*time.Second, "cmd", "deviceidle", "whitelist")
	return err == nil && strings.Contains(out, ","+androidPkg+",")
}

// installAPK installs a private copy of the shipped APK with apkd-install.
func installAPK() error {
	dir, err := os.MkdirTemp("", "sfbridge-apk-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	tmp := filepath.Join(dir, "sfbridge.apk")
	if err := copyFile(apkFile, tmp); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, apkdInstall, tmp).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, firstLine(string(out)))
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
