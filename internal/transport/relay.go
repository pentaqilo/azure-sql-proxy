package transport

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"time"

	"azure-sql-proxy/internal/metrics"
)

func Relay(idle time.Duration, client, remote net.Conn, halfClose bool) error {
	done := make(chan error, 2)
	pump := func(dst, src net.Conn, count *atomic.Int64) {
		buf := make([]byte, 32768)
		for {
			if idle > 0 {
				deadline := time.Now().Add(idle)
				src.SetDeadline(deadline)
				dst.SetDeadline(deadline)
			}
			n, err := src.Read(buf)
			if n > 0 {
				written, writeErr := dst.Write(buf[:n])
				count.Add(int64(written))
				if writeErr != nil {
					done <- writeErr
					return
				}
			}
			if err != nil {
				if halfClose && errors.Is(err, io.EOF) {
					if writer, ok := dst.(interface{ CloseWrite() error }); ok {
						done <- writer.CloseWrite()
						return
					}
				}
				done <- err
				return
			}
		}
	}
	go pump(client, remote, &metrics.Received)
	go pump(remote, client, &metrics.Sent)
	err := <-done
	if !halfClose || err != nil {
		for _, conn := range []net.Conn{client, remote} {
			if tlsConn, ok := conn.(*tls.Conn); ok {
				conn = tlsConn.NetConn()
			}
			conn.Close()
		}
	}
	other := <-done
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return other
	}
	return err
}
