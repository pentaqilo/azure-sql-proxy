package proxy

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	"azure-sql-proxy/internal/tds"
)

func TestLocalLoginCredentials(t *testing.T) {
	login := func(user, password string) []byte {
		b := make([]byte, 94)
		for i, s := range map[int]string{40: user, 44: password} {
			v := tds.Wide(s)
			if i == 44 {
				for j, c := range v {
					v[j] = (c<<4 | c>>4) ^ 0xa5
				}
			}
			binary.LittleEndian.PutUint16(b[i:], uint16(len(b)))
			binary.LittleEndian.PutUint16(b[i+2:], uint16(len(v)/2))
			b = append(b, v...)
		}
		return b
	}
	local := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}
	remote := &net.TCPAddr{IP: net.ParseIP("192.0.2.1")}
	client := login("me@example.com", "")
	p := Instance{Username: "me@example.com"}
	if p.authorizeLocal(client, local) {
		t.Fatal("missing password accepted in protected mode")
	}
	p.Passwordless = true
	if !p.authorizeLocal(client, local) || p.authorizeLocal(client, remote) || p.authorizeLocal(client, nil) {
		t.Fatal("incorrect peer validation")
	}
	now := time.Now()
	for range 10 {
		if p.checkLogin(nil, local, now) {
			t.Fatal("invalid login accepted")
		}
	}
	if p.checkLogin(client, local, now) {
		t.Fatal("burst not limited")
	}
	other := &net.TCPAddr{IP: net.IPv6loopback}
	if !p.checkLogin(client, other, now) || !p.checkLogin(client, local, now.Add(time.Second)) {
		t.Fatal("unrelated or recovered peer blocked")
	}
	p.Password = "something"
	if p.authorizeLocal(login(p.Username, p.Password), local) {
		t.Fatal("inconsistent passwordless state accepted")
	}
	if !tds.Authorize(login("me@example.com", ""), "me@example.com", "") ||
		tds.Authorize(login("different", ""), "me@example.com", "") ||
		tds.Authorize(login("me@example.com", "something"), "me@example.com", "") ||
		!tds.Authorize(login("local-admin", "something"), "local-admin", "something") {
		t.Fatal("incorrect local credential check")
	}
}
