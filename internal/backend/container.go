package backend

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Container runs each sandbox as a Docker or rootless Podman container from
// the sandbox image. Both CLIs accept the same flags used here.
type Container struct {
	CLI       string // "docker" or "podman"
	Image     string
	Agent     string // label value so List only sees this agent's containers
	Advertise string // host workers use to reach published ports
	MemoryMB  int
	CPUs      float64
	PidsLimit int
	ExtraArgs []string
	// NoNetwork starts containers with no network at all (--network none).
	// sandboxd then listens on a Unix socket in a host directory under
	// SockDir, and this process forwards a TCP port on Advertise to it, so
	// workers and the API on other machines still reach sandboxd while the
	// code inside cannot open any connection. Linux only: on Docker Desktop
	// for Mac the host cannot connect to a socket made inside the VM.
	NoNetwork bool
	SockDir   string

	mu   sync.Mutex
	fwds map[string]net.Listener
}

// Name implements Backend.
func (c *Container) Name() string { return c.CLI }

func (c *Container) run(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, c.CLI, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", c.CLI, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// Create starts a container publishing sandboxd's port on an ephemeral host
// port and waits until Health answers.
func (c *Container) Create(ctx context.Context, id string) (string, error) {
	args := []string{"run", "-d", "--name", "asi-" + id, "--label", "asi.agent=" + c.Agent,
		"--env", "ASI_SANDBOX_ID=" + id}
	var sockDir string
	if c.NoNetwork {
		sockDir = filepath.Join(c.SockDir, id)
		if err := os.MkdirAll(sockDir, 0o777); err != nil {
			return "", err
		}
		_ = os.Chmod(sockDir, 0o777) // container root may be another host uid (rootful Docker)
		args = append(args, "--network", "none", "-v", sockDir+":/run/asi")
	} else {
		args = append(args, "-p", c.Advertise+"::7000")
	}
	if c.MemoryMB > 0 {
		args = append(args, "--memory", fmt.Sprintf("%dm", c.MemoryMB))
	}
	if c.CPUs > 0 {
		args = append(args, "--cpus", fmt.Sprint(c.CPUs))
	}
	if c.PidsLimit > 0 {
		args = append(args, "--pids-limit", fmt.Sprint(c.PidsLimit))
	}
	args = append(args, c.ExtraArgs...)
	args = append(args, c.Image, "--id", id)
	if c.NoNetwork {
		// A later --listen overrides the image's entrypoint default.
		args = append(args, "--listen", "unix:///run/asi/sandboxd.sock")
	}
	if _, err := c.run(ctx, args...); err != nil {
		_ = c.Destroy(context.Background(), id)
		return "", err
	}
	var ep string
	if c.NoNetwork {
		addr, err := c.forward(id, filepath.Join(sockDir, "sandboxd.sock"))
		if err != nil {
			_ = c.Destroy(context.Background(), id)
			return "", err
		}
		ep = "tcp://" + addr
	} else {
		port, err := c.run(ctx, "port", "asi-"+id, "7000/tcp")
		if err != nil {
			_ = c.Destroy(context.Background(), id)
			return "", err
		}
		// "127.0.0.1:49153" (possibly several lines for IPv4 and IPv6). Empty
		// if the container already exited (for example killed at start).
		f := strings.Fields(port)
		if len(f) == 0 {
			_ = c.Destroy(context.Background(), id)
			return "", fmt.Errorf("%s port: no published port for asi-%s (container exited?)", c.CLI, id)
		}
		ep = "tcp://" + f[0]
	}
	hctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := WaitHealthy(hctx, ep); err != nil {
		_ = c.Destroy(context.Background(), id)
		return "", err
	}
	return ep, nil
}

// forward listens on an ephemeral TCP port on Advertise and relays each
// connection to the sandbox's Unix socket.
func (c *Container) forward(id, sock string) (string, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(c.Advertise, "0"))
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	if c.fwds == nil {
		c.fwds = map[string]net.Listener{}
	}
	c.fwds[id] = ln
	c.mu.Unlock()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go relay(conn, sock)
		}
	}()
	return ln.Addr().String(), nil
}

func relay(conn net.Conn, sock string) {
	relayWith(conn, func() (net.Conn, error) { return net.DialTimeout("unix", sock, 5*time.Second) })
}

// relayWith copies bytes both ways between conn and a connection from dial.
func relayWith(conn net.Conn, dial func() (net.Conn, error)) {
	defer func() { _ = conn.Close() }()
	up, err := dial()
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) {
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}
	go cp(up, conn)
	go cp(conn, up)
	<-done
	<-done
}

// Destroy removes the container.
func (c *Container) Destroy(ctx context.Context, id string) error {
	c.mu.Lock()
	if ln, ok := c.fwds[id]; ok {
		_ = ln.Close()
		delete(c.fwds, id)
	}
	c.mu.Unlock()
	if c.NoNetwork {
		defer func() { _ = os.RemoveAll(filepath.Join(c.SockDir, id)) }()
	}
	_, err := c.run(ctx, "rm", "-f", "asi-"+id)
	if err != nil && strings.Contains(err.Error(), "No such container") {
		return nil
	}
	return err
}

// List returns the ids of this agent's running containers.
func (c *Container) List(ctx context.Context) ([]string, error) {
	out, err := c.run(ctx, "ps", "--filter", "label=asi.agent="+c.Agent, "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, n := range strings.Fields(out) {
		ids = append(ids, strings.TrimPrefix(n, "asi-"))
	}
	return ids, nil
}

// Foreign lists containers on this host made by other pool managers (any
// asi.agent label but this one), as container name -> agent id. Rootless
// Podman storage is per node, so these are on this machine.
func (c *Container) Foreign(ctx context.Context) (map[string]string, error) {
	tmpl := `{{.Names}} {{index .Labels "asi.agent"}}` // podman: Labels is a map
	if c.CLI == "docker" {
		tmpl = `{{.Names}} {{.Label "asi.agent"}}`
	}
	out, err := c.run(ctx, "ps", "-a", "--filter", "label=asi.agent", "--format", tmpl)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] != c.Agent {
			m[f[0]] = f[1]
		}
	}
	return m, nil
}

// RemoveName force-removes a container by name.
func (c *Container) RemoveName(ctx context.Context, name string) error {
	_, err := c.run(ctx, "rm", "-f", name)
	return err
}
