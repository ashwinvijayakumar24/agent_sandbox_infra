package sandboxd

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1/sandboxdv1connect"
)

// Handler returns an http.Handler serving the daemon.
func Handler(s *Server) http.Handler {
	mux := http.NewServeMux()
	path, h := sandboxdv1connect.NewDaemonServiceHandler(s)
	mux.Handle(path, h)
	return mux
}

// NewHTTPServer returns a server speaking HTTP/1.1 and unencrypted HTTP/2.
func NewHTTPServer(h http.Handler) *http.Server {
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetUnencryptedHTTP2(true)
	srv.Protocols = &p
	return srv
}

// Dialer opens a raw connection to a sandboxd. Address forms:
//
//	tcp://host:port
//	unix:///path/to.sock
//	fcvsock:///path/to/vsock.sock:PORT   (Firecracker host-side vsock: connect
//	                                      to the Unix socket, then send
//	                                      "CONNECT PORT\n" and read "OK ...")
type Dialer func(ctx context.Context) (net.Conn, error)

// ParseAddress returns a dialer and the base URL to use with it.
func ParseAddress(addr string) (Dialer, string, error) {
	var d net.Dialer
	switch {
	case strings.HasPrefix(addr, "tcp://"):
		hp := strings.TrimPrefix(addr, "tcp://")
		return func(ctx context.Context) (net.Conn, error) { return d.DialContext(ctx, "tcp", hp) }, "http://" + hp, nil
	case strings.HasPrefix(addr, "unix://"):
		p := strings.TrimPrefix(addr, "unix://")
		return func(ctx context.Context) (net.Conn, error) { return d.DialContext(ctx, "unix", p) }, "http://sandboxd", nil
	case strings.HasPrefix(addr, "fcvsock://"):
		rest := strings.TrimPrefix(addr, "fcvsock://")
		i := strings.LastIndex(rest, ":")
		if i < 0 {
			return nil, "", fmt.Errorf("fcvsock address needs :PORT: %q", addr)
		}
		p, port := rest[:i], rest[i+1:]
		return func(ctx context.Context) (net.Conn, error) {
			c, err := d.DialContext(ctx, "unix", p)
			if err != nil {
				return nil, err
			}
			if dl, ok := ctx.Deadline(); ok {
				_ = c.SetDeadline(dl)
			}
			if _, err := fmt.Fprintf(c, "CONNECT %s\n", port); err != nil {
				c.Close()
				return nil, err
			}
			br := bufio.NewReader(c)
			line, err := br.ReadString('\n')
			if err != nil || !strings.HasPrefix(line, "OK ") {
				c.Close()
				return nil, fmt.Errorf("vsock handshake: %q %v", line, err)
			}
			_ = c.SetDeadline(time.Time{})
			if br.Buffered() > 0 {
				c.Close()
				return nil, fmt.Errorf("vsock handshake: unexpected bytes after OK")
			}
			return c, nil
		}, "http://sandboxd", nil
	}
	return nil, "", fmt.Errorf("unknown sandboxd address %q", addr)
}

// NewClient returns a DaemonService client for an address.
func NewClient(addr string) (sandboxdv1connect.DaemonServiceClient, error) {
	c, _, err := newClient(addr)
	return c, err
}

func newClient(addr string) (sandboxdv1connect.DaemonServiceClient, func(), error) {
	dial, base, err := ParseAddress(addr)
	if err != nil {
		return nil, nil, err
	}
	tr := &http.Transport{
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
	}
	var p http.Protocols
	p.SetUnencryptedHTTP2(true)
	tr.Protocols = &p
	hc := &http.Client{Transport: tr}
	return sandboxdv1connect.NewDaemonServiceClient(hc, base, connect.WithGRPC()), tr.CloseIdleConnections, nil
}
