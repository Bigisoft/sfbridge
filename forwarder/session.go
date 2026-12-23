package main

// The Sailfish session user and running other programs. A Jolla phone has
// one session user, "defaultuser" (uid 100000); it is looked up once here so
// its uid, gid and home are not spread through the code, with those values
// as the fallback.

import (
	"context"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
	"time"
)

type sessionUser struct {
	name     string
	uid, gid uint32
	home     string
}

var session = lookupSession()

func lookupSession() sessionUser {
	s := sessionUser{name: "defaultuser", uid: 100000, gid: 100000, home: "/home/defaultuser"}
	u, err := user.Lookup(s.name)
	if err != nil {
		u, err = user.LookupId(strconv.Itoa(int(s.uid)))
	}
	if err != nil {
		return s
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if err1 != nil || err2 != nil {
		return s
	}
	s.name, s.uid, s.gid = u.Username, uint32(uid), uint32(gid)
	if u.HomeDir != "" {
		s.home = u.HomeDir
	}
	return s
}

// privilegedGID is the "privileged" group that guards the user's contacts
// and messages databases; Sailfish runs contactsd as the session user with
// this group, so a lookup run the same way reads exactly what it may.
func privilegedGID() uint32 {
	if g, err := user.LookupGroup("privileged"); err == nil {
		if id, err := strconv.ParseUint(g.Gid, 10, 32); err == nil {
			return uint32(id)
		}
	}
	return 995
}

// asSessionUser makes cmd run as the session user with group gid, no
// supplementary groups and a minimal environment, instead of as root.
func asSessionUser(cmd *exec.Cmd, gid uint32) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: session.uid, Gid: gid, Groups: []uint32{}},
	}
	cmd.Env = []string{"HOME=" + session.home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.Dir = "/"
}

// command is exec.CommandContext with a WaitDelay: when a command is killed
// (or exits) but its children still hold its output open, Wait gives up
// after a few seconds instead of blocking for good.
func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 3 * time.Second
	return cmd
}
