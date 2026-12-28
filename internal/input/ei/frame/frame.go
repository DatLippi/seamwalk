// Package frame reads and writes the messages of the EI protocol (libei), the way a compositor hands over input.
//
// A message is a header of 16 bytes (object id 8, length 4, opcode 4) and its arguments, everything in the byte order
// of the machine and in steps of 4 bytes. A file descriptor is no argument in the bytes: it travels beside the stream
// (SCM_RIGHTS) and belongs to the next message that asks for one.
package frame

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"syscall"
)

const (
	// Header is the size of the message header.
	Header = 16
	// MaxMessage is the largest message; libei draws the line at the same place.
	MaxMessage = 1 << 20
	// ServerID is the first object id the compositor hands out; ids of the client lie below.
	ServerID uint64 = 0xff00000000000000
)

var ne = binary.NativeEndian

// Writer collects messages, so that several of them leave in one write.
type Writer struct {
	buf   []byte
	start int // start of the open message, -1 = none
}

// Begin starts a message. End must follow before the next one.
func (w *Writer) Begin(object uint64, opcode uint32) *Writer {
	w.start = len(w.buf)
	w.buf = ne.AppendUint64(w.buf, object)
	w.buf = ne.AppendUint32(w.buf, 0) // length, filled in by End
	w.buf = ne.AppendUint32(w.buf, opcode)
	return w
}

func (w *Writer) Uint(v uint32) *Writer   { w.buf = ne.AppendUint32(w.buf, v); return w }
func (w *Writer) Int(v int32) *Writer     { return w.Uint(uint32(v)) }
func (w *Writer) Long(v uint64) *Writer   { w.buf = ne.AppendUint64(w.buf, v); return w }
func (w *Writer) Float(v float32) *Writer { return w.Uint(math.Float32bits(v)) }

// Text writes the length including the closing zero byte, the text, and fills up to a multiple of 4.
func (w *Writer) Text(s string) *Writer {
	w.Uint(uint32(len(s) + 1))
	w.buf = append(append(w.buf, s...), 0)
	for len(w.buf)%4 != 0 {
		w.buf = append(w.buf, 0)
	}
	return w
}

// End closes the message.
func (w *Writer) End() { ne.PutUint32(w.buf[w.start+8:], uint32(len(w.buf)-w.start)) }

// Bytes returns everything written so far.
func (w *Writer) Bytes() []byte { return w.buf }

// Message is one received message. The arguments are read in order; the first mistake sticks and is returned by Done.
type Message struct {
	Object uint64
	Opcode uint32
	args   []byte
	err    error
}

var errShort = errors.New("message too short for its arguments")

func (m *Message) take(n int) []byte {
	if m.err != nil {
		return nil
	}
	if len(m.args) < n {
		m.err = errShort
		return nil
	}
	b := m.args[:n]
	m.args = m.args[n:]
	return b
}

func (m *Message) Uint() uint32 {
	if b := m.take(4); b != nil {
		return ne.Uint32(b)
	}
	return 0
}

func (m *Message) Int() int32 { return int32(m.Uint()) }

func (m *Message) Long() uint64 {
	if b := m.take(8); b != nil {
		return ne.Uint64(b)
	}
	return 0
}

// Float reads NaN and infinity as 0. They must not travel on into the pointer position, but they are no reason to end
// the connection either: mutter 51.2 does send such motion (seen when a visitor enters).
func (m *Message) Float() float64 {
	f := float64(math.Float32frombits(m.Uint()))
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

// Text reads a string; length 0 stands for "none" and gives "".
func (m *Message) Text() string {
	n := int64(m.Uint())
	if n == 0 || m.err != nil {
		return ""
	}
	if n > int64(len(m.args)) {
		m.err = errShort
		return ""
	}
	b := m.take(int((n + 3) / 4 * 4))
	if b == nil {
		return ""
	}
	if b[n-1] != 0 {
		m.err = errors.New("text without closing zero byte")
		return ""
	}
	return string(b[:n-1])
}

// Done says whether all arguments were there and nothing was left over.
func (m *Message) Done() error {
	if m.err == nil && len(m.args) > 0 {
		m.err = fmt.Errorf("%d bytes too many", len(m.args))
	}
	return m.err
}

// Reader takes the stream apart into messages and keeps the file descriptors that came with it.
type Reader struct {
	c    *net.UnixConn
	buf  []byte
	fds  []int
	tmp  []byte
	oob  []byte
	busy int // length of the message handed out last, removed on the next call
}

// NewReader reads from c.
func NewReader(c *net.UnixConn) *Reader {
	return &Reader{c: c, tmp: make([]byte, 16<<10), oob: make([]byte, syscall.CmsgSpace(28*4))}
}

// parse returns the first whole message in the buffer, nil if there is none yet.
func (r *Reader) parse() (*Message, error) {
	r.buf, r.busy = r.buf[r.busy:], 0
	if len(r.buf) < Header {
		return nil, nil
	}
	n := ne.Uint32(r.buf[8:])
	if n < Header || n > MaxMessage || n%4 != 0 {
		return nil, fmt.Errorf("ei: message with invalid length %d", n)
	}
	if len(r.buf) < int(n) {
		return nil, nil
	}
	r.busy = int(n)
	return &Message{Object: ne.Uint64(r.buf), Opcode: ne.Uint32(r.buf[12:]), args: r.buf[Header:n:n]}, nil
}

// Next waits for the next message. It is valid until the following call.
func (r *Reader) Next() (*Message, error) {
	for {
		m, err := r.parse()
		if m != nil || err != nil {
			return m, err
		}
		if len(r.buf) == 0 {
			r.closeFDs() // everything that came with these messages has been handled; nobody asks for them any more
		}
		n, on, flags, _, err := r.c.ReadMsgUnix(r.tmp, r.oob)
		if err != nil {
			return nil, err // io.EOF when the other side has closed
		}
		if on > 0 {
			cms, err := syscall.ParseSocketControlMessage(r.oob[:on])
			if err != nil {
				return nil, fmt.Errorf("ei: control message: %w", err)
			}
			for i := range cms {
				fds, err := syscall.ParseUnixRights(&cms[i])
				if err == nil {
					r.fds = append(r.fds, fds...)
				}
			}
		}
		if flags&syscall.MSG_CTRUNC != 0 {
			return nil, errors.New("ei: too many file descriptors at once")
		}
		r.buf = append(r.buf, r.tmp[:n]...)
	}
}

// FD hands over the oldest file descriptor; the caller closes it.
func (r *Reader) FD() (int, error) {
	if len(r.fds) == 0 {
		return -1, errors.New("file descriptor missing")
	}
	fd := r.fds[0]
	r.fds = r.fds[1:]
	return fd, nil
}

func (r *Reader) closeFDs() {
	for _, fd := range r.fds {
		syscall.Close(fd)
	}
	r.fds = nil
}

// Close closes the file descriptors nobody took. The connection belongs to the caller.
func (r *Reader) Close() { r.closeFDs() }
