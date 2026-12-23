package main

// Ringing calls. Sailfish shows an incoming call as a full-screen call
// window, not as a notification, so the notification watcher never sees it.
// This watches oFono on the system bus instead: when a call starts ringing
// (state "incoming", or "waiting" during another call) the Android app posts
// an "Incoming call" notification with the caller's name from the Sailfish
// contacts; as soon as the call is answered, rejected or missed it is
// removed. Missed calls and SMS already reach the watch as regular Sailfish
// notifications from commhistoryd.

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/godbus/dbus/v5"
)

var contactsDB = session.home + "/.local/share/system/privileged/Contacts/qtcontacts-sqlite/contacts.db"

// Looks a number up by its last digits, so +44 7700 900123 and 07700900123
// match; prints the display label or nothing. Read-only.
const lookupPy = `
import sqlite3, sys
d = "".join(ch for ch in sys.argv[2] if ch.isdigit())[-8:]
if len(d) < 6:
    sys.exit(0)
c = sqlite3.connect("file:" + sys.argv[1] + "?mode=ro", uri=True)
for num, label in c.execute(
        "SELECT p.normalizedNumber, l.displayLabel FROM PhoneNumbers p "
        "JOIN DisplayLabels l ON l.contactId = p.contactId "
        "JOIN Contacts c ON c.contactId = p.contactId "
        "WHERE (c.deleted IS NULL OR c.deleted = 0) AND p.normalizedNumber LIKE ?", ("%" + d,)):
    if label:
        print(label)
        break
`

type callWatch struct {
	out     *outbox
	mu      sync.Mutex
	ringing map[dbus.ObjectPath]bool
}

func watchCalls(out *outbox) {
	for {
		if err := watchCallsOnce(out); err != nil {
			log.Printf("calls: %v", err)
		}
		time.Sleep(10 * time.Second)
	}
}

func watchCallsOnce(out *outbox) error {
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer sys.Close()
	// only call signals sent by oFono itself: any program on the system bus
	// may emit a signal with these names, so the bus filters by sender and
	// each signal is checked against oFono's current unique name as well
	if err := sys.AddMatchSignal(dbus.WithMatchSender("org.ofono"), dbus.WithMatchInterface("org.ofono.VoiceCallManager")); err != nil {
		return err
	}
	if err := sys.AddMatchSignal(dbus.WithMatchSender("org.ofono"), dbus.WithMatchInterface("org.ofono.VoiceCall"), dbus.WithMatchMember("PropertyChanged")); err != nil {
		return err
	}
	var ofono string
	fromOfono := func(sender string) bool {
		if sender != "" && sender == ofono {
			return true
		}
		// oFono restarted (new unique name) or first signal: ask the bus
		var owner string
		if sys.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, "org.ofono").Store(&owner) != nil {
			return false
		}
		ofono = owner
		return sender == ofono
	}
	w := &callWatch{out: out, ringing: map[dbus.ObjectPath]bool{}}
	ch := make(chan *dbus.Signal, 32)
	sys.Signal(ch)
	for s := range ch {
		if !fromOfono(s.Sender) {
			continue
		}
		switch s.Name {
		case "org.ofono.VoiceCallManager.CallAdded":
			if len(s.Body) < 2 {
				continue
			}
			path, _ := s.Body[0].(dbus.ObjectPath)
			props, _ := s.Body[1].(map[string]dbus.Variant)
			state, _ := props["State"].Value().(string)
			if state == "incoming" || state == "waiting" {
				num, _ := props["LineIdentification"].Value().(string)
				name, _ := props["Name"].Value().(string)
				w.ring(path, num, name)
			}
		case "org.ofono.VoiceCallManager.CallRemoved":
			if len(s.Body) > 0 {
				path, _ := s.Body[0].(dbus.ObjectPath)
				w.stop(path)
			}
		case "org.ofono.VoiceCall.PropertyChanged":
			if len(s.Body) < 2 {
				continue
			}
			if k, _ := s.Body[0].(string); k == "State" {
				v, _ := s.Body[1].(dbus.Variant)
				if st, _ := v.Value().(string); st != "incoming" && st != "waiting" {
					w.stop(s.Path)
				}
			}
		}
	}
	return nil
}

func (w *callWatch) ring(path dbus.ObjectPath, num, netName string) {
	w.mu.Lock()
	if w.ringing[path] {
		w.mu.Unlock()
		return
	}
	w.ringing[path] = true
	w.mu.Unlock()

	title := contactName(num)
	if title == "" {
		title = strings.TrimSpace(netName)
	}
	body := "Incoming call"
	switch {
	case title != "" && hasDigits(num):
		body = "Incoming call, " + num
	case title == "" && hasDigits(num):
		title = num
	case title == "":
		title = "Unknown caller"
	}
	w.out.send([]string{"am", "broadcast", "-f", "32", "-n", receiver, "-a", "org.sfbridge.POST",
		"--es", "id", enc(callID(path)),
		"--es", "app", enc("Phone"),
		"--es", "title", enc(title),
		"--es", "body", enc(body),
		"--es", "kind", enc("call")})
}

func (w *callWatch) stop(path dbus.ObjectPath) {
	w.mu.Lock()
	was := w.ringing[path]
	delete(w.ringing, path)
	w.mu.Unlock()
	if was {
		w.out.send([]string{"am", "broadcast", "-f", "32", "-n", receiver, "-a", "org.sfbridge.CANCEL",
			"--es", "id", enc(callID(path))})
	}
}

func callID(p dbus.ObjectPath) string { return "call-" + string(p) }

func hasDigits(s string) bool {
	for _, r := range s {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// contactName returns the Sailfish contact's display name for a number, or
// "". It gives up after 2 seconds so a slow lookup never delays the watch
// notification much. The lookup runs as the session user with the
// privileged group, like contactsd, not as root.
func contactName(num string) string {
	if !hasDigits(num) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := command(ctx, "/usr/bin/python3", "-I", "-c", lookupPy, contactsDB, num)
	asSessionUser(cmd, privilegedGID())
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
