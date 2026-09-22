package device

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/camera"
)

// Run enrolls, serves the local Object Analytics endpoint, and heartbeats until ctx ends.
func Run(ctx context.Context, conn *camera.Connector, listen string, every time.Duration) error {
	if every <= 0 {
		every = 30 * time.Second
	}
	backoff := time.Second
	for {
		err := conn.Enroll()
		if err == nil {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
	var srv *http.Server
	if listen != "" {
		srv = &http.Server{
			Addr:              listen,
			Handler:           OAHandler(conn.HandleOA),
			ReadHeaderTimeout: 5 * time.Second,
		}
		ln, err := net.Listen("tcp", listen)
		if err != nil {
			return err
		}
		go func() { _ = srv.Serve(ln) }()
		defer func() {
			shut, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = srv.Shutdown(shut)
		}()
	}
	_ = conn.Heartbeat()
	_ = conn.Drain()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return ctx.Err()
		case <-tick.C:
			_ = conn.Heartbeat()
			_ = conn.Drain()
		}
	}
}
