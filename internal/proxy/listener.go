package proxy

import (
	"context"
	"log/slog"
	"net"
	"sync"

	"azure-sql-proxy/internal/metrics"
)

func (p *Instance) Start(ctx context.Context, l net.Listener, listeners, workers *sync.WaitGroup) {
	context.AfterFunc(ctx, func() { l.Close() })
	listeners.Go(func() {
		slots := make(chan struct{}, p.Limit)
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			metrics.Total.Add(1)
			select {
			case slots <- struct{}{}:
				workers.Go(func() {
					metrics.Active.Add(1)
					defer func() { metrics.Active.Add(-1); <-slots }()
					if e := p.serve(c); e != nil {
						metrics.Failed.Add(1)
						slog.Error("connection", "error", e)
					}
				})
			default:
				c.Close()
				metrics.Failed.Add(1)
			}
		}
	})
}
