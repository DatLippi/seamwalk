// Package wl enthält Umgehungen für Fehler in go-wayland (Stand 2023): PutString schreibt die aufgefüllte statt der
// echten Länge, darum lehnt der Compositor Namen wie "wl_compositor" ab.
package wl

import (
	"encoding/binary"

	"github.com/rajveermalviya/go-wayland/wayland/client"
)

// PutString schreibt einen Wayland-String: Länge einschließlich NUL, danach die Bytes, aufgefüllt auf 4.
func PutString(dst []byte, v string, _ int) {
	binary.LittleEndian.PutUint32(dst[:4], uint32(len(v)+1))
	copy(dst[4:], []byte(v))
}

// Bind ersetzt Registry.Bind mit der richtigen Stringlänge.
func Bind(reg *client.Registry, name uint32, iface string, version uint32, id client.Proxy) error {
	padded := client.PaddedLen(len(iface) + 1)
	n := 8 + 4 + (4 + padded) + 4 + 4
	buf := make([]byte, n)
	l := 0
	client.PutUint32(buf[l:], reg.ID())
	l += 4
	client.PutUint32(buf[l:], uint32(n<<16|0))
	l += 4
	client.PutUint32(buf[l:], name)
	l += 4
	PutString(buf[l:l+4+padded], iface, padded)
	l += 4 + padded
	client.PutUint32(buf[l:], version)
	l += 4
	client.PutUint32(buf[l:], id.ID())
	return reg.Context().WriteMsg(buf, nil)
}
