package proxy

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

// Each failed login adds one second of debt, up to a burst of ten.
// Blocked attempts never extend the wait. Keep state bounded per listener.
type loginLimiter struct {
	mu    sync.Mutex
	until map[netip.Addr]time.Time
}

func (p *Instance) checkLogin(b []byte, remote net.Addr, now time.Time) bool {
	peer, ok := remote.(*net.TCPAddr)
	if !ok || peer == nil {
		return false
	}
	ip := peer.AddrPort().Addr().Unmap()
	if !ip.IsValid() {
		return false
	}
	l := &p.logins
	l.mu.Lock()
	defer l.mu.Unlock()
	until := l.until[ip]
	if until.IsZero() && len(l.until) >= 1024 {
		for addr, expiry := range l.until {
			if !expiry.After(now) {
				delete(l.until, addr)
			}
		}
		if len(l.until) >= 1024 {
			// Share one overflow bucket when all entries are active.
			ip = netip.Addr{}
			until = l.until[ip]
		}
	}
	if until.Sub(now) > 9*time.Second {
		return false
	}
	if p.authorizeLocal(b, remote) {
		return true
	}
	if l.until == nil {
		l.until = make(map[netip.Addr]time.Time)
	}
	if until.Before(now) {
		until = now
	}
	l.until[ip] = until.Add(time.Second)
	return false
}
