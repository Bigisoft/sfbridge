package main

// Keep the Sailfish screen awake while an Android app on screen asks for it,
// as Android itself would: a video app (Instagram, YouTube, ...) holds a
// screen wake lock or sets FLAG_KEEP_SCREEN_ON while it plays, but Sailfish
// ignores those, so the screen dims and blanks mid-video.
//
// Every few seconds while the display is on and the window on top belongs to
// App Support, read Android's wake locks (dumpsys power); while one of the
// screen kind is held, ask mce for a display blanking pause (lasts 60 s, so
// it is refreshed). Android apps in the background never keep the screen on,
// even when they still hold a lock (App Support keeps them "visible").

import (
	"bufio"
	"context"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	mceService = "com.nokia.mce"
	mcePath    = "/com/nokia/mce/request"
	mceIface   = "com.nokia.mce.request"
	compositor = "org.nemomobile.compositor"
)

func runKeepAwake() error {
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer sys.Close()
	mce := sys.Object(mceService, mcePath)
	comp := sys.Object(compositor, "/")
	paused := false
	setPause := func(on bool, why string) {
		if on {
			if err := mce.Call(mceIface+".req_display_blanking_pause", 0).Err; err != nil {
				log.Printf("keep awake: %v", err)
				return
			}
		} else if paused {
			_ = mce.Call(mceIface+".req_display_cancel_blanking_pause", 0).Err
		}
		paused = on
	}
	for {
		var display string
		if err := mce.Call(mceIface+".get_display_status", 0).Store(&display); err != nil {
			return err
		}
		if display != "on" && display != "dim" {
			setPause(false, "display "+display)
			time.Sleep(10 * time.Second)
			continue
		}
		var pid int32
		_ = comp.Call(compositor+".privateTopmostWindowProcessId", 0).Store(&pid)
		android := isAndroidWindow(int(pid))
		if !android {
			setPause(false, "no Android app on screen")
		} else if lock := screenWakeLock(); lock != "" {
			setPause(true, lock)
		} else {
			setPause(false, "no screen wake lock")
		}
		time.Sleep(8 * time.Second)
	}
}

// isAndroidWindow: the process owning the top window runs in App Support
// (its cgroup is the appsupport service) or is App Support's window bridge.
func isAndroidWindow(pid int) bool {
	if pid <= 0 {
		return false
	}
	p := "/proc/" + strconv.Itoa(pid)
	if b, err := os.ReadFile(p + "/cgroup"); err == nil && strings.Contains(string(b), "appsupport") {
		return true
	}
	if b, err := os.ReadFile(p + "/comm"); err == nil {
		c := strings.TrimSpace(string(b))
		return strings.HasPrefix(c, "apkd") || strings.HasPrefix(c, "appsupport")
	}
	return false
}

// screenWakeLock returns a short description of a screen-kind wake lock held
// in Android, or "" when there is none.
func screenWakeLock() string {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, attach, "dumpsys", "power").Output()
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	in := false
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "Wake Locks:") {
			in = true
			continue
		}
		if !in {
			continue
		}
		if !strings.HasPrefix(l, "  ") {
			break // end of the section
		}
		for _, k := range []string{"SCREEN_BRIGHT_WAKE_LOCK", "SCREEN_DIM_WAKE_LOCK", "FULL_WAKE_LOCK"} {
			if strings.Contains(l, k) {
				f := strings.Fields(l)
				if len(f) > 1 {
					return f[1]
				}
				return k
			}
		}
	}
	return ""
}
