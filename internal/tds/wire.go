package tds

import (
	"bytes"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"unicode/utf16"
)

var le = binary.LittleEndian
var ErrMalformed = errors.New("invalid or unsupported TDS message")

func Wide(s string) []byte {
	var b []byte
	for _, v := range utf16.Encode([]rune(s)) {
		b = le.AppendUint16(b, v)
	}
	return b
}

func Message(r io.Reader, kind byte) ([]byte, error) {
	var b []byte
	for i := 0; i < 512; i++ {
		var h [8]byte
		if _, e := io.ReadFull(r, h[:]); e != nil {
			return nil, e
		}
		n := int(binary.BigEndian.Uint16(h[2:])) - 8
		if n < 0 || h[0] != kind && !(kind == 4 && h[0] == 18) || len(b)+n > 1048576 {
			return nil, ErrMalformed
		}
		p := make([]byte, n)
		if _, e := io.ReadFull(r, p); e != nil {
			return nil, e
		}
		b = append(b, p...)
		if h[1]&1 != 0 {
			return b, nil
		}
	}
	return nil, ErrMalformed
}

func Send(w io.Writer, k byte, b []byte) error {
	for id := byte(1); len(b) > 0; id++ {
		n := min(len(b), 4088)
		h := []byte{k, 0, 0, 0, 0, 0, id, 0}
		binary.BigEndian.PutUint16(h[2:], uint16(n+8))
		if n == len(b) {
			h[1] = 1
		}
		if _, e := w.Write(append(h, b[:n]...)); e != nil {
			return e
		}
		b = b[n:]
	}
	return nil
}

type framed struct {
	net.Conn
	raw     bool
	buf     []byte
	in, out byte
}

func (f *framed) Read(p []byte) (int, error) {
	if f.raw {
		return f.Conn.Read(p)
	}
	if len(f.buf) == 0 {
		var e error
		f.buf, e = Message(f.Conn, f.in)
		if e != nil {
			return 0, e
		}
	}
	n := copy(p, f.buf)
	f.buf = f.buf[n:]
	return n, nil
}

func (f *framed) Write(p []byte) (int, error) {
	if f.raw {
		return f.Conn.Write(p)
	}
	if e := Send(f.Conn, f.out, p); e != nil {
		return 0, e
	}
	return len(p), nil
}

func Handshake(c net.Conn, cfg *tls.Config, server bool) (*tls.Conn, error) {
	f := &framed{Conn: c, in: 4, out: 18}
	var t *tls.Conn
	if server {
		f.in, f.out = 18, 4
		t = tls.Server(f, cfg)
	} else {
		t = tls.Client(f, cfg)
	}
	if e := t.Handshake(); e != nil {
		return nil, e
	}
	f.raw = true
	return t, nil
}

func Prelogin(enc byte, fed bool) []byte {
	opts := [][]byte{{15, 0, 7, 208, 0, 0}, {enc}, {0}, {0, 0, 0, 0}, {0}}
	if fed {
		opts = append(opts, nil, []byte{1})
	}
	offset := 26
	if fed {
		offset += 5
	}
	var h, data []byte
	for i, v := range opts {
		if v == nil {
			continue
		}
		h = append(h, byte(i), 0, byte(offset+len(data)), 0, byte(len(v)))
		data = append(data, v...)
	}
	return append(append(h, 255), data...)
}

func Option(b []byte, id byte) byte {
	full := b
	for len(b) >= 1 && b[0] != 255 {
		if len(b) < 5 {
			return 255
		}
		if b[0] == id {
			n := int(binary.BigEndian.Uint16(b[1:]))
			if n < len(full) && binary.BigEndian.Uint16(b[3:]) == 1 {
				return full[n]
			}
			return 255
		}
		b = b[5:]
	}
	return 255
}

func field(b []byte, i int) ([]byte, error) {
	if len(b) < 94 {
		return nil, ErrMalformed
	}
	o, n := int(le.Uint16(b[i:])), 2*int(le.Uint16(b[i+2:]))
	if o+n > len(b) {
		return nil, ErrMalformed
	}
	return b[o : o+n], nil
}

func Authorize(b []byte, username, password string) bool {
	u, e := field(b, 40)
	p, err := field(b, 44)
	want := Wide(password)
	for i, v := range want {
		want[i] = (v<<4 | v>>4) ^ 0xa5
	}
	return e == nil && err == nil && username != "" && bytes.Equal(u, Wide(username)) && subtle.ConstantTimeCompare(want, p) == 1
}

func Login(b []byte, host, token string, echo bool) ([]byte, error) {
	if len(b) < 94 || int(le.Uint32(b)) != len(b) || b[7] != 0x74 || b[25]&128 != 0 || b[27]&1 != 0 {
		return nil, ErrMalformed
	}
	if token == "" {
		// Only rewrite the logical server. Keep the client's database field intact.
		if len(b) > 65535 {
			return nil, ErrMalformed
		}
		out := bytes.Clone(b)
		server := Wide(host)
		le.PutUint16(out[52:], uint16(len(out)))
		le.PutUint16(out[54:], uint16(len(server)/2))
		out = append(out, server...)
		le.PutUint32(out, uint32(len(out)))
		return out, nil
	}
	out := make([]byte, 94)
	copy(out, b[:36])
	out[27] = 0x10
	copy(out[72:], b[72:78])
	ptr := 0
	for _, i := range []int{36, 40, 44, 48, 52, 60, 64, 68, 78, 82, 86, 56} {
		if len(out) > 65535 {
			return nil, ErrMalformed
		}
		le.PutUint16(out[i:], uint16(len(out)))
		v, e := field(b, i)
		if e != nil {
			return nil, e
		}
		switch i {
		case 40, 44, 78, 82, 86:
			v = nil
		case 52:
			v = Wide(host)
		case 56:
			ptr = len(out)
			out = append(out, 0, 0, 0, 0)
			le.PutUint16(out[58:], 4)
			continue
		}
		le.PutUint16(out[i+2:], uint16(len(v)/2))
		out = append(out, v...)
	}
	le.PutUint32(out[ptr:], uint32(len(out)))
	tok := Wide(token)
	out = append(out, 2)
	out = le.AppendUint32(out, uint32(len(tok)+5))
	flags := byte(2)
	if echo {
		flags++
	}
	out = append(out, flags)
	out = le.AppendUint32(out, uint32(len(tok)))
	out = append(out, tok...)
	out = append(out, 255)
	le.PutUint32(out, uint32(len(out)))
	return out, nil
}

// Strip the FEDAUTH acknowledgement that a SQL-password client did not request.
func Response(b []byte, fed bool) ([]byte, bool, error) {
	var out []byte
	ack := false
	for len(b) > 0 {
		n := 0
		switch b[0] {
		case 0xfd, 0xfe, 0xff:
			n = 13
		case 0xe3, 0xaa, 0xab, 0xad, 0xed, 0xa9:
			if len(b) < 3 {
				return nil, false, ErrMalformed
			}
			n = 3 + int(le.Uint16(b[1:]))
			if b[0] == 0xe3 && n > 3 && len(b) >= 4 && b[3] == 20 {
				return nil, false, errors.New("Azure SQL Redirect unsupported; Proxy policy required")
			}
			if b[0] == 0xad {
				ack = true
			}
		case 0xae:
			b = b[1:]
			var features []byte
			for len(b) > 0 && b[0] != 255 {
				if len(b) < 5 {
					return nil, false, ErrMalformed
				}
				size := uint64(le.Uint32(b[1:])) + 5
				if size > uint64(len(b)) {
					return nil, false, ErrMalformed
				}
				if !fed || b[0] != 2 {
					features = append(features, b[:size]...)
				}
				b = b[size:]
			}
			if len(b) == 0 {
				return nil, false, ErrMalformed
			}
			b = b[1:]
			if len(features) > 0 {
				out = append(out, 0xae)
				out = append(out, features...)
				out = append(out, 255)
			}
			continue
		default:
			return nil, false, fmt.Errorf("unexpected login token %x", b[0])
		}
		if n > len(b) {
			return nil, false, ErrMalformed
		}
		out = append(out, b[:n]...)
		b = b[n:]
	}
	return out, ack, nil
}
