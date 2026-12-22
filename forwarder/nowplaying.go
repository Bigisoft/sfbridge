package main

// Now playing: Sailfish only shows media controls on the lock screen. This
// keeps one Sailfish notification in the Events view for the active MPRIS
// player (for example YT Music through App Support), with Play/Pause and Next
// buttons, and removes it when playback stops or the player goes away.

import (
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	mprisPrefix    = "org.mpris.MediaPlayer2."
	mprisPath      = "/org/mpris/MediaPlayer2"
	mprisPlayer    = "org.mpris.MediaPlayer2.Player"
	npAppName      = "Now playing"
	pausedLifetime = 10 * time.Minute
)

type playerState struct {
	name     string // well-known bus name
	identity string // player's display name
	status   string // Playing / Paused / Stopped
	title    string
	artist   string
}

type nowPlaying struct {
	conn     *dbus.Conn
	owners   map[string]string // unique name -> well-known name
	players  map[string]*playerState
	active   string // well-known name shown in the notification
	notifID  uint32
	pausedAt time.Time
}

func runNowPlaying(addr string) error {
	conn, err := dbus.Connect(addr)
	if err != nil {
		return fmt.Errorf("now playing connect: %w", err)
	}
	defer conn.Close()

	np := &nowPlaying{conn: conn, owners: map[string]string{}, players: map[string]*playerState{}}

	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"), dbus.WithMatchObjectPath(mprisPath)); err != nil {
		return err
	}
	if err := conn.AddMatchSignal(dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg0Namespace("org.mpris.MediaPlayer2")); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 64)
	conn.Signal(ch)

	var names []string
	if err := conn.BusObject().Call("org.freedesktop.DBus.ListNames", 0).Store(&names); err != nil {
		return err
	}
	for _, n := range names {
		if strings.HasPrefix(n, mprisPrefix) {
			np.addPlayer(n)
		}
	}
	np.refresh()

	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case sig, ok := <-ch:
			if !ok {
				np.close()
				return fmt.Errorf("now playing connection closed")
			}
			np.onSignal(sig)
		case <-tick.C:
			np.refresh()
		}
	}
}

func (np *nowPlaying) addPlayer(name string) {
	var owner string
	if err := np.conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, name).Store(&owner); err != nil {
		return
	}
	np.owners[owner] = name
	p := &playerState{name: name}
	obj := np.conn.Object(name, mprisPath)
	if v, err := obj.GetProperty("org.mpris.MediaPlayer2.Identity"); err == nil {
		p.identity, _ = v.Value().(string)
	}
	if v, err := obj.GetProperty(mprisPlayer + ".PlaybackStatus"); err == nil {
		p.status, _ = v.Value().(string)
	}
	if v, err := obj.GetProperty(mprisPlayer + ".Metadata"); err == nil {
		if md, ok := v.Value().(map[string]dbus.Variant); ok {
			p.title, p.artist = parseMetadata(md)
		}
	}
	np.players[name] = p
	if p.status == "Playing" {
		np.active = name
	}
}

func (np *nowPlaying) onSignal(sig *dbus.Signal) {
	switch sig.Name {
	case "org.freedesktop.DBus.NameOwnerChanged":
		if len(sig.Body) < 3 {
			return
		}
		name, _ := sig.Body[0].(string)
		oldOwner, _ := sig.Body[1].(string)
		newOwner, _ := sig.Body[2].(string)
		if !strings.HasPrefix(name, mprisPrefix) {
			return
		}
		if oldOwner != "" {
			delete(np.owners, oldOwner)
			delete(np.players, name)
			if np.active == name {
				np.active = ""
			}
		}
		if newOwner != "" {
			np.addPlayer(name)
		}
		np.refresh()

	case "org.freedesktop.DBus.Properties.PropertiesChanged":
		if len(sig.Body) < 2 {
			return
		}
		iface, _ := sig.Body[0].(string)
		if iface != mprisPlayer {
			return
		}
		name, ok := np.owners[sig.Sender]
		if !ok {
			return
		}
		p := np.players[name]
		if p == nil {
			return
		}
		changed, _ := sig.Body[1].(map[string]dbus.Variant)
		if v, ok := changed["PlaybackStatus"]; ok {
			p.status, _ = v.Value().(string)
			if p.status == "Playing" {
				np.active = name
			}
		}
		if v, ok := changed["Metadata"]; ok {
			if md, ok := v.Value().(map[string]dbus.Variant); ok {
				p.title, p.artist = parseMetadata(md)
			}
		}
		np.refresh()
	}
}

// refresh shows, updates or removes the notification for the active player.
func (np *nowPlaying) refresh() {
	p := np.players[np.active]
	if p == nil || p.status == "Stopped" || p.status == "" || (p.title == "" && p.artist == "") {
		np.close()
		return
	}
	if p.status == "Paused" {
		if np.pausedAt.IsZero() {
			np.pausedAt = time.Now()
		} else if time.Since(np.pausedAt) > pausedLifetime {
			np.close()
			return
		}
	} else {
		np.pausedAt = time.Time{}
	}

	summary := p.title
	if summary == "" {
		summary = p.artist
	}
	body := p.artist
	app := p.identity
	if app == "" {
		app = "Media"
	}
	if p.status == "Paused" {
		body = strings.TrimSpace(body + " (paused)")
	}
	toggle := "Pause"
	if p.status != "Playing" {
		toggle = "Play"
	}
	remote := func(method string) string {
		return fmt.Sprintf("%s %s %s %s", p.name, mprisPath, mprisPlayer, method)
	}
	hints := map[string]dbus.Variant{
		"x-nemo-remote-action-default":   dbus.MakeVariant(fmt.Sprintf("%s %s org.mpris.MediaPlayer2 Raise", p.name, mprisPath)),
		"x-nemo-remote-action-playpause": dbus.MakeVariant(remote("PlayPause")),
		"x-nemo-remote-action-next":      dbus.MakeVariant(remote("Next")),
		"x-nemo-display-on":              dbus.MakeVariant(false),
		"urgency":                        dbus.MakeVariant(byte(0)),
		"x-nemo-feedback":                dbus.MakeVariant(""),
		"x-nemo-user-removable":          dbus.MakeVariant(true),
	}
	actions := []string{"default", "", "playpause", toggle, "next", "Next"}

	var id uint32
	err := np.conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call(
		"org.freedesktop.Notifications.Notify", 0,
		npAppName+": "+app, np.notifID, "icon-m-music", summary, body, actions, hints, int32(0)).Store(&id)
	if err != nil {
		log.Printf("now playing: notify failed: %v", err)
		return
	}
	if np.notifID == 0 {
		log.Printf("now playing: showing %s", app)
	}
	np.notifID = id
}

func (np *nowPlaying) close() {
	if np.notifID == 0 {
		return
	}
	np.conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").Call(
		"org.freedesktop.Notifications.CloseNotification", 0, np.notifID)
	log.Printf("now playing: removed")
	np.notifID = 0
	np.pausedAt = time.Time{}
}

func parseMetadata(md map[string]dbus.Variant) (title, artist string) {
	if v, ok := md["xesam:title"]; ok {
		title, _ = v.Value().(string)
	}
	if v, ok := md["xesam:artist"]; ok {
		switch a := v.Value().(type) {
		case []string:
			artist = strings.Join(a, ", ")
		case string:
			artist = a
		}
	}
	return
}
