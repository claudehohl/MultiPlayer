//go:build !android

package mediakeys

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
)

// On Linux the desktop takes the media keys and hands them to a music player
// over D-Bus. Which programs are music players it learns from MPRIS: they own
// a name below org.mpris.MediaPlayer2 on the session bus and answer to the
// two interfaces here. XFCE's panel, GNOME, KDE and playerctl all work so.
//
// Grabbing the keys from X instead would fail where the desktop has them
// already, and does not exist on Wayland.
const (
	objPath     = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = "org.mpris.MediaPlayer2.Player"
	propsIface  = "org.freedesktop.DBus.Properties"
	busName     = "org.mpris.MediaPlayer2.multiplayer"
)

// Watch announces the player to the desktop. Without a session bus, as on the
// Pi panel, there is no desktop to hand over any keys, and nothing happens.
func Watch(ctx context.Context, log *slog.Logger, h Handlers) *Keys {
	k := &Keys{states: make(chan State, 1)}
	go func() {
		if err := serve(ctx, log, h, k.states); err != nil {
			log.Debug("no media keys", "error", err)
		}
	}()
	return k
}

func serve(ctx context.Context, log *slog.Logger, h Handlers, states <-chan State) error {
	// Not SessionBus: without a bus it runs dbus-launch, which would leave a
	// daemon behind on the Pi.
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.Auth(nil); err != nil {
		return err
	}
	if err := conn.Hello(); err != nil {
		return err
	}

	p := &props{}
	call := func(f func()) func() *dbus.Error {
		return func() *dbus.Error { f(); return nil }
	}
	nothing := call(func() {})
	for iface, methods := range map[string]map[string]any{
		// Both are off (CanRaise, CanQuit), but the interface has them.
		rootIface: {"Raise": nothing, "Quit": nothing},
		playerIface: {
			"PlayPause": call(h.PlayPause),
			"Play":      call(h.Play),
			"Pause":     call(h.Pause),
			// The player knows no stop, only pause.
			"Stop":     call(h.Pause),
			"Next":     call(h.Next),
			"Previous": call(h.Prev),
		},
		propsIface: {"Get": p.get, "GetAll": p.getAll, "Set": p.set},
	} {
		if err := conn.ExportMethodTable(methods, objPath, iface); err != nil {
			return err
		}
	}
	if err := conn.Export(introspect.Introspectable(introspection), objPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}

	// The name comes last. XFCE's panel asks for the properties the moment
	// the name appears, and passes over a player that does not answer.
	name := busName
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err == nil && reply != dbus.RequestNameReplyPrimaryOwner {
		// Another instance, with another database. MPRIS has this ending
		// for it.
		name = fmt.Sprintf("%s.instance%d", busName, os.Getpid())
		reply, err = conn.RequestName(name, dbus.NameFlagDoNotQueue)
	}
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fmt.Errorf("the name %s is taken", name)
	}
	log.Info("media keys: announced to the desktop", "name", name)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-conn.Context().Done():
			return fmt.Errorf("the session bus is gone")
		case s := <-states:
			if err := conn.Emit(objPath, propsIface+".PropertiesChanged", playerIface, p.show(s), []string{}); err != nil {
				return err
			}
		}
	}
}

// props answers org.freedesktop.DBus.Properties. The prop package of godbus
// does the same, but changes the metadata map in place - an album would stay
// for the next song without one - and panics when the bus goes away.
type props struct {
	mu    sync.Mutex
	state State
	song  int // counts the songs, for their ids
}

// show takes the new state and returns the properties that depend on it.
func (p *props) show(s State) map[string]dbus.Variant {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.Title != p.state.Title || s.Artist != p.state.Artist || s.Album != p.state.Album {
		p.song++
	}
	p.state = s
	return p.changing()
}

// changing are the properties that change. Under lock.
func (p *props) changing() map[string]dbus.Variant {
	// XFCE's panel gives the keys to the player that began to play last. It
	// learns of that only from this property.
	status := "Stopped"
	meta := map[string]dbus.Variant{}
	if s := p.state; s.Loaded {
		status = "Paused"
		if s.Playing {
			status = "Playing"
		}
		meta["mpris:trackid"] = dbus.MakeVariant(dbus.ObjectPath(fmt.Sprintf("/ch/multiplayer/song/%d", p.song)))
		meta["xesam:title"] = dbus.MakeVariant(clean(s.Title))
		if s.Artist != "" {
			meta["xesam:artist"] = dbus.MakeVariant([]string{clean(s.Artist)})
		}
		if s.Album != "" {
			meta["xesam:album"] = dbus.MakeVariant(clean(s.Album))
		}
		if s.Length > 0 {
			meta["mpris:length"] = dbus.MakeVariant(s.Length.Microseconds())
		}
	}
	return map[string]dbus.Variant{
		"PlaybackStatus": dbus.MakeVariant(status),
		"Metadata":       dbus.MakeVariant(meta),
	}
}

// clean makes a text fit for D-Bus. The bus throws a program out that sends
// invalid UTF-8 or a zero byte, and a file name or an old tag can have both.
func clean(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "")
}

func (p *props) getAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case rootIface:
		return map[string]dbus.Variant{
			"Identity": dbus.MakeVariant("MultiPlayer"),
			// The name of deploy/desktop/multiplayer.desktop, for the icon.
			"DesktopEntry":        dbus.MakeVariant("multiplayer"),
			"CanQuit":             dbus.MakeVariant(false),
			"CanRaise":            dbus.MakeVariant(false),
			"HasTrackList":        dbus.MakeVariant(false),
			"SupportedUriSchemes": dbus.MakeVariant([]string{}),
			"SupportedMimeTypes":  dbus.MakeVariant([]string{}),
		}, nil
	case playerIface:
		p.mu.Lock()
		all := p.changing()
		p.mu.Unlock()
		for _, can := range []string{"CanGoNext", "CanGoPrevious", "CanPlay", "CanPause", "CanControl"} {
			all[can] = dbus.MakeVariant(true)
		}
		all["CanSeek"] = dbus.MakeVariant(false)
		return all, nil
	}
	return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{iface})
}

func (p *props) get(iface, name string) (dbus.Variant, *dbus.Error) {
	all, err := p.getAll(iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	v, ok := all[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{name})
	}
	return v, nil
}

func (p *props) set(_, name string, _ dbus.Variant) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{name})
}

const introspection = introspect.IntrospectDeclarationString + `<node>
<interface name="org.mpris.MediaPlayer2">
	<method name="Raise"/>
	<method name="Quit"/>
	<property name="Identity" type="s" access="read"/>
	<property name="DesktopEntry" type="s" access="read"/>
	<property name="CanQuit" type="b" access="read"/>
	<property name="CanRaise" type="b" access="read"/>
	<property name="HasTrackList" type="b" access="read"/>
	<property name="SupportedUriSchemes" type="as" access="read"/>
	<property name="SupportedMimeTypes" type="as" access="read"/>
</interface>
<interface name="org.mpris.MediaPlayer2.Player">
	<method name="PlayPause"/>
	<method name="Play"/>
	<method name="Pause"/>
	<method name="Stop"/>
	<method name="Next"/>
	<method name="Previous"/>
	<property name="PlaybackStatus" type="s" access="read"/>
	<property name="Metadata" type="a{sv}" access="read"/>
	<property name="CanGoNext" type="b" access="read"/>
	<property name="CanGoPrevious" type="b" access="read"/>
	<property name="CanPlay" type="b" access="read"/>
	<property name="CanPause" type="b" access="read"/>
	<property name="CanSeek" type="b" access="read"/>
	<property name="CanControl" type="b" access="read"/>
</interface>
<interface name="org.freedesktop.DBus.Properties">
	<method name="Get">
		<arg name="interface" type="s" direction="in"/>
		<arg name="property" type="s" direction="in"/>
		<arg name="value" type="v" direction="out"/>
	</method>
	<method name="GetAll">
		<arg name="interface" type="s" direction="in"/>
		<arg name="properties" type="a{sv}" direction="out"/>
	</method>
	<method name="Set">
		<arg name="interface" type="s" direction="in"/>
		<arg name="property" type="s" direction="in"/>
		<arg name="value" type="v" direction="in"/>
	</method>
	<signal name="PropertiesChanged">
		<arg name="interface" type="s"/>
		<arg name="changed_properties" type="a{sv}"/>
		<arg name="invalidated_properties" type="as"/>
	</signal>
</interface>
<interface name="org.freedesktop.DBus.Introspectable">
	<method name="Introspect">
		<arg name="xml" type="s" direction="out"/>
	</method>
</interface>
</node>`
