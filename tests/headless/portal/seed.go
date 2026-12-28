package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"time"
	"unicode/utf16"

	"github.com/godbus/dbus/v5"

	"github.com/datlippi/seamwalk/internal/input/portal"
)

// restoreData is what a portal backend keeps of a permission the user gave; the portal hands it back for the token.
type restoreData struct {
	Session string
	Version uint32
	Data    dbus.Variant
}

// seed stores the permissions as if the user had allowed both dialogs once and ticked "remember". Nobody can click a
// dialog here, so without a valid permission the test would wait for an answer that never comes.
func seed(d *desktop, file string) error {
	v := dbus.MakeVariant
	remote := v(qtMap(map[string]any{"screenShareEnabled": false, "devices": uint32(3), "clipboardEnabled": false}))
	capture := v(qtMap(map[string]any{"capabilities": uint32(3), "clipboard_enabled": false}))
	session := "KDE"
	if d.kind == "gnome" {
		session = "GNOME"
		now := time.Now().UnixMicro()
		type stream struct {
			ID, Type uint32
			Data     dbus.Variant
		}
		remote = v(struct {
			Created, Used int64
			Devices       uint32
			Clipboard     bool
			Streams       []stream
		}{now, now, 3, false, []stream{}})
		capture = v(struct {
			Created, Used int64
			Capabilities  uint32
			Clipboard     bool
		}{now, now, 3, false})
	}
	store := d.bus.Object("org.freedesktop.impl.portal.PermissionStore", "/org/freedesktop/impl/portal/PermissionStore")
	tokens := map[string]string{"agreed": "yes"}
	for key, p := range map[string]struct {
		table, token string
		data         dbus.Variant
	}{
		"remote_desktop": {"remote-desktop", newUUID(), remote},
		"input_capture":  {"input-capture", newUUID(), capture},
	} {
		if err := store.Call("org.freedesktop.impl.portal.PermissionStore.Set", 0, p.table, true, p.token,
			map[string][]string{portal.AppID: {"yes"}}, v(restoreData{session, 1, p.data})).Err; err != nil {
			return err
		}
		tokens[key] = p.token
	}
	b, _ := json.Marshal(tokens)
	return os.WriteFile(file, b, 0o600)
}

// newUUID: the portal takes only tokens in this form.
func newUUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// qtMap writes a QVariantMap as QDataStream does (Qt 6), the form in which KDE keeps its data.
func qtMap(m map[string]any) []byte {
	be := binary.BigEndian
	b := be.AppendUint32(nil, uint32(len(m)))
	for k, v := range m {
		u := utf16.Encode([]rune(k))
		b = be.AppendUint32(b, uint32(2*len(u)))
		for _, c := range u {
			b = be.AppendUint16(b, c)
		}
		switch v := v.(type) { // type id, not null, value
		case bool:
			b = append(be.AppendUint32(b, 1), 0, byte(b2i(v)))
		case uint32:
			b = be.AppendUint32(append(be.AppendUint32(b, 3), 0), v)
		}
	}
	return b
}
