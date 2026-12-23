// sfbridge watches Sailfish OS notifications on the user's session bus and
// copies them into App Support (Android) through the org.sfbridge receiver,
// so Android companion apps such as Garmin Connect can forward them.
//
// It must run as root: root may monitor the user's session bus, and only root
// can use appsupport-attach to deliver the broadcast.
package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	notifIface   = "org.freedesktop.Notifications"
	attach       = "/usr/sbin/appsupport-attach"
	receiver     = "org.sfbridge/.Rx"
	skipFile     = "/etc/sfbridge/skip"
	maxBodyRunes = 1000
)

var busAddr = envOr("SFBRIDGE_BUS", fmt.Sprintf("unix:path=/run/user/%d/dbus/user_bus_socket", session.uid))

// friendly names for common Sailfish notification owners
var appNames = map[string]string{
	"commhistoryd":      "Messages",
	"voicecall-ui":      "Phone",
	"jolla-voicecall":   "Phone",
	"jolla-messages":    "Messages",
	"jolla-email":       "Email",
	"jolla-calendar":    "Calendar",
	"jolla-clock":       "Clock",
	"timed":             "Clock",
	"messageserver5":    "Email",
	"buteo-oopp-runner": "Sync",
}

type pending struct {
	app, title, body, category string
}

type bridge struct {
	mon, ctl  *dbus.Conn
	mu        sync.Mutex
	waiting   map[string]pending // sender/serial -> Notify call awaiting its reply
	forwarded map[uint32]bool    // Sailfish ids copied to Android
	senderOK  map[string]bool    // cache: may this sender's notifications be copied?
	skip      map[string]bool    // app names never copied
	out       *outbox            // broadcasts for App Support
}

// maxWaiting bounds the Notify calls awaiting a reply: a call answered with
// an error never gets a reply here, so its entry would stay for good
const maxWaiting = 256

func main() {
	log.SetFlags(0)
	// The Events view media widget replaced the "Now playing" notification;
	// set SFBRIDGE_NOWPLAYING=1 in the service environment to bring it back.
	go func() {
		if os.Getenv("SFBRIDGE_NOWPLAYING") != "1" {
			return
		}
		for {
			if err := runNowPlaying(busAddr); err != nil {
				log.Printf("now playing: %v; retrying in 10s", err)
			}
			time.Sleep(10 * time.Second)
		}
	}()
	go runAndroidSetup()
	// one broadcast worker and one call watcher for the whole run: they do
	// not depend on the session bus, so a session bus retry keeps them
	out := newOutbox()
	go out.worker()
	go watchCalls(out)
	go func() {
		for {
			if err := runKeepAwake(); err != nil {
				log.Printf("keep awake: %v; retrying in 10s", err)
			}
			time.Sleep(10 * time.Second)
		}
	}()
	for {
		if err := run(out); err != nil {
			log.Printf("sfbridge: %v; retrying in 10s", err)
		}
		time.Sleep(10 * time.Second)
	}
}

func run(out *outbox) error {
	mon, err := dbus.Connect(busAddr)
	if err != nil {
		return fmt.Errorf("connect monitor: %w", err)
	}
	defer mon.Close()
	ctl, err := dbus.Connect(busAddr)
	if err != nil {
		return fmt.Errorf("connect control: %w", err)
	}
	defer ctl.Close()

	b := &bridge{
		mon: mon, ctl: ctl,
		waiting:   map[string]pending{},
		forwarded: map[uint32]bool{},
		senderOK:  map[string]bool{},
		skip:      loadSkip(),
		out:       out,
	}

	// only the replies and signals of the notification server (lipstick): the
	// bus matches sender against the current owner of the well-known name, so
	// no other program's method returns reach this monitor
	rules := []string{
		"type='method_call',interface='" + notifIface + "',member='Notify'",
		"type='method_return',sender='" + notifIface + "'",
		"type='signal',sender='" + notifIface + "',interface='" + notifIface + "',member='NotificationClosed'",
	}
	call := mon.BusObject().Call("org.freedesktop.DBus.Monitoring.BecomeMonitor", 0, rules, uint32(0))
	if call.Err != nil {
		return fmt.Errorf("become monitor: %w", call.Err)
	}
	ch := make(chan *dbus.Message, 256)
	mon.Eavesdrop(ch)
	log.Printf("sfbridge: watching notifications on %s", busAddr)

	for msg := range ch {
		b.handle(msg)
	}
	return fmt.Errorf("monitor connection closed")
}

func (b *bridge) handle(msg *dbus.Message) {
	switch msg.Type {
	case dbus.TypeMethodCall:
		b.onNotify(msg)
	case dbus.TypeMethodReply:
		b.onReply(msg)
	case dbus.TypeSignal:
		b.onClosed(msg)
	}
}

// Notify(app_name s, replaces_id u, icon s, summary s, body s, actions as, hints a{sv}, timeout i)
func (b *bridge) onNotify(msg *dbus.Message) {
	if len(msg.Body) < 8 {
		return
	}
	appName, _ := msg.Body[0].(string)
	summary, _ := msg.Body[3].(string)
	body, _ := msg.Body[4].(string)
	hints, _ := msg.Body[6].(map[string]dbus.Variant)
	sender, _ := msg.Headers[dbus.FieldSender].Value().(string)

	category := hintString(hints, "category")
	if category == "" {
		category = hintString(hints, "x-nemo-category")
	}
	if hintBool(hints, "transient") {
		return
	}
	if summary == "" && body == "" {
		summary = hintString(hints, "x-nemo-preview-summary")
		body = hintString(hints, "x-nemo-preview-body")
	}
	if summary == "" && body == "" {
		return
	}
	if b.skip[appName] || !b.senderAllowed(sender) {
		return
	}
	display := appName
	if n, ok := appNames[appName]; ok {
		display = n
	}
	b.mu.Lock()
	if len(b.waiting) >= maxWaiting {
		clear(b.waiting)
	}
	b.waiting[fmt.Sprintf("%s/%d", sender, msg.Serial())] = pending{display, summary, truncate(body), category}
	b.mu.Unlock()
}

func (b *bridge) onReply(msg *dbus.Message) {
	dest, _ := msg.Headers[dbus.FieldDestination].Value().(string)
	rs, _ := msg.Headers[dbus.FieldReplySerial].Value().(uint32)
	key := fmt.Sprintf("%s/%d", dest, rs)
	b.mu.Lock()
	p, ok := b.waiting[key]
	if ok {
		delete(b.waiting, key)
	}
	b.mu.Unlock()
	if !ok || len(msg.Body) < 1 {
		return
	}
	id, ok := msg.Body[0].(uint32)
	if !ok {
		return
	}
	b.mu.Lock()
	b.forwarded[id] = true
	b.mu.Unlock()
	b.out.send([]string{"am", "broadcast", "-f", "32", "-n", receiver, "-a", "org.sfbridge.POST",
		"--es", "id", enc(fmt.Sprintf("sf-%d", id)),
		"--es", "app", enc(p.app),
		"--es", "title", enc(p.title),
		"--es", "body", enc(p.body)})
}

// NotificationClosed(id u, reason u)
func (b *bridge) onClosed(msg *dbus.Message) {
	if len(msg.Body) < 1 {
		return
	}
	id, ok := msg.Body[0].(uint32)
	if !ok {
		return
	}
	b.mu.Lock()
	was := b.forwarded[id]
	delete(b.forwarded, id)
	b.mu.Unlock()
	if !was {
		return
	}
	b.out.send([]string{"am", "broadcast", "-f", "32", "-n", receiver, "-a", "org.sfbridge.CANCEL",
		"--es", "id", enc(fmt.Sprintf("sf-%d", id))})
}

// senderAllowed rejects notifications that App Support itself put into Sailfish
// (they came from Android already), which would otherwise loop back.
func (b *bridge) senderAllowed(sender string) bool {
	if sender == "" {
		return false
	}
	b.mu.Lock()
	ok, cached := b.senderOK[sender]
	b.mu.Unlock()
	if cached {
		return ok
	}
	var pid uint32
	err := b.ctl.BusObject().Call("org.freedesktop.DBus.GetConnectionUnixProcessID", 0, sender).Store(&pid)
	ok = true
	if err == nil {
		cmd, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		c := strings.ReplaceAll(string(cmd), "\x00", " ")
		// our own "Now playing" notification stays on the phone
		if int(pid) == os.Getpid() {
			ok = false
		} else if strings.Contains(c, "apkd-bridge") || strings.Contains(c, "appsupport") || strings.Contains(c, "alien") {
			ok = false
		}
	}
	b.mu.Lock()
	b.senderOK[sender] = ok
	b.mu.Unlock()
	return ok
}

// outbox queues broadcasts for App Support; one worker sends them in order.
type outbox struct {
	q        chan []string
	dropping atomic.Bool // queue overflowed and that was logged
}

func newOutbox() *outbox { return &outbox{q: make(chan []string, 64)} }

// send never blocks the caller. When the queue is full (App Support stuck)
// the oldest broadcast goes: the newest state matters most, such as a call
// that stopped ringing or a notification that was closed.
func (o *outbox) send(args []string) {
	for {
		select {
		case o.q <- args:
			return
		default:
		}
		select {
		case <-o.q:
			if !o.dropping.Swap(true) {
				log.Printf("broadcast queue full; dropping the oldest broadcasts")
			}
		default:
		}
	}
}

func (o *outbox) worker() {
	down := false // App Support was not running at the last broadcast
	for args := range o.q {
		if len(o.q) == 0 {
			o.dropping.Store(false) // caught up: log the next overflow again
		}
		if !appsupportActive() {
			if !down {
				log.Printf("App Support is not running; broadcasts are dropped until it runs")
				down = true
			}
			continue
		}
		down = false
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := command(ctx, attach, args...).CombinedOutput()
		cancel()
		if err != nil {
			log.Printf("broadcast failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
	}
}

func loadSkip() map[string]bool {
	m := map[string]bool{}
	f, err := os.Open(skipFile)
	if err != nil {
		return m
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if t := strings.TrimSpace(s.Text()); t != "" && !strings.HasPrefix(t, "#") {
			m[t] = true
		}
	}
	return m
}

func hintString(h map[string]dbus.Variant, k string) string {
	if v, ok := h[k]; ok {
		if s, ok := v.Value().(string); ok {
			return s
		}
	}
	return ""
}

func hintBool(h map[string]dbus.Variant, k string) bool {
	if v, ok := h[k]; ok {
		if b, ok := v.Value().(bool); ok {
			return b
		}
	}
	return false
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) > maxBodyRunes {
		return string(r[:maxBodyRunes]) + "…"
	}
	return s
}

func enc(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func firstWord(s string) string {
	if i := strings.IndexByte(s, ' '); i > 0 {
		return s[:i]
	}
	return s
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
