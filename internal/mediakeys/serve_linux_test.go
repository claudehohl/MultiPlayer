//go:build !android

package mediakeys

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeBus is as much of a session bus as one player needs: it lets the player
// in, grants its name and plays the desktop that asks and calls. A real
// dbus-daemon does not start in every place the tests run.
type fakeBus struct {
	t      *testing.T
	conn   net.Conn
	r      *bufio.Reader
	serial uint32
}

func (b *fakeBus) login() {
	if c, err := b.r.ReadByte(); err != nil || c != 0 {
		b.t.Fatal("no zero byte at the start", err)
	}
	for {
		line, err := b.r.ReadString('\n')
		if err != nil {
			b.t.Fatal(err)
		}
		switch line = strings.TrimSpace(line); {
		case line == "BEGIN":
			return
		case strings.HasPrefix(line, "AUTH EXTERNAL"):
			fmt.Fprint(b.conn, "OK 0123456789abcdef0123456789abcdef\r\n")
		case line == "AUTH":
			fmt.Fprint(b.conn, "REJECTED EXTERNAL\r\n")
		default:
			fmt.Fprint(b.conn, "ERROR\r\n")
		}
	}
}

func (b *fakeBus) read() *dbus.Message {
	m, err := dbus.DecodeMessage(b.r)
	if err != nil {
		b.t.Fatal(err)
	}
	return m
}

func (b *fakeBus) send(m *dbus.Message) uint32 {
	b.serial++
	m.Headers[dbus.FieldSender] = dbus.MakeVariant("org.freedesktop.DBus")
	if len(m.Body) > 0 {
		m.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(m.Body...))
	}
	var buf bytes.Buffer
	if err := m.EncodeTo(&buf, binary.LittleEndian); err != nil {
		b.t.Fatal(err)
	}
	// godbus lets only its own connections number a message.
	binary.LittleEndian.PutUint32(buf.Bytes()[8:], b.serial)
	if _, err := b.conn.Write(buf.Bytes()); err != nil {
		b.t.Fatal(err)
	}
	return b.serial
}

// grant answers the next call, which must be to the bus itself.
func (b *fakeBus) grant(member string, reply any) *dbus.Message {
	m := b.read()
	if got := m.Headers[dbus.FieldMember].Value(); got != member {
		b.t.Fatalf("the player called %v, want %s", got, member)
	}
	b.send(&dbus.Message{Type: dbus.TypeMethodReply, Body: []any{reply},
		Headers: map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(m.Serial())}})
	return m
}

// call calls the player as a desktop does.
func (b *fakeBus) call(iface, member string, args ...any) *dbus.Message {
	serial := b.send(&dbus.Message{Type: dbus.TypeMethodCall, Body: args, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldPath: dbus.MakeVariant(objPath), dbus.FieldInterface: dbus.MakeVariant(iface), dbus.FieldMember: dbus.MakeVariant(member)}})
	for {
		m := b.read()
		if m.Type == dbus.TypeSignal {
			continue
		}
		if got := m.Headers[dbus.FieldReplySerial].Value(); got != serial {
			b.t.Fatalf("%s: an answer to %v, want %d", member, got, serial)
		}
		return m
	}
}

func TestDesktopPressesTheKeys(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", fmt.Sprintf("tcp:host=127.0.0.1,port=%d", l.Addr().(*net.TCPAddr).Port))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pressed := make(chan string, 10)
	key := func(name string) func() { return func() { pressed <- name } }
	k := Watch(ctx, slog.New(slog.DiscardHandler), Handlers{PlayPause: key("playpause"), Play: key("play"), Pause: key("pause"),
		Next: key("next"), Prev: key("prev")})

	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	b := &fakeBus{t: t, conn: conn, r: bufio.NewReader(conn)}
	b.login()
	b.grant("Hello", ":1.1")
	// The first name is taken by another instance.
	if m := b.grant("RequestName", uint32(dbus.RequestNameReplyExists)); m.Body[0] != busName {
		t.Errorf("asked for the name %v", m.Body[0])
	}
	if m := b.grant("RequestName", uint32(dbus.RequestNameReplyPrimaryOwner)); !strings.HasPrefix(m.Body[0].(string), busName+".instance") {
		t.Errorf("asked for the second name %v", m.Body[0])
	}

	for _, c := range []struct{ member, want string }{{"PlayPause", "playpause"}, {"Play", "play"}, {"Pause", "pause"},
		{"Stop", "pause"}, {"Next", "next"}, {"Previous", "prev"}} {
		if m := b.call(playerIface, c.member); m.Type != dbus.TypeMethodReply {
			t.Fatalf("%s: %v", c.member, m)
		}
		if got := <-pressed; got != c.want {
			t.Errorf("%s pressed %s, want %s", c.member, got, c.want)
		}
	}

	if m := b.call(propsIface, "GetAll", rootIface); m.Body[0].(map[string]dbus.Variant)["Identity"].Value() != "MultiPlayer" {
		t.Errorf("identity: %v", m.Body)
	}
	if m := b.call(propsIface, "Get", playerIface, "PlaybackStatus"); m.Body[0].(dbus.Variant).Value() != "Stopped" {
		t.Errorf("status before a song: %v", m.Body)
	}
	k.Show(State{Loaded: true, Playing: true, Title: "Song"})
	m := b.read()
	if m.Type != dbus.TypeSignal || m.Headers[dbus.FieldMember].Value() != "PropertiesChanged" {
		t.Fatalf("no news of the song: %v", m)
	}
	if got := m.Body[1].(map[string]dbus.Variant)["PlaybackStatus"].Value(); got != "Playing" {
		t.Errorf("the desktop is told %v, want Playing", got)
	}
}
