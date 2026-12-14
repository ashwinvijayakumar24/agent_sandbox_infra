//go:build linux

package main

import (
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/mdlayher/vsock"
)

func listenVsock(port uint32) (net.Listener, error) { return vsock.Listen(port, nil) }

// setupCgroups prepares /sys/fs/cgroup/asi for per-run child cgroups. cgroup
// v2 forbids enabling controllers for children of a cgroup that has its own
// processes (except at the real root), so sandboxd first moves itself into a
// leaf, then enables memory and pids for the tree.
func setupCgroups() (string, error) {
	const base = "/sys/fs/cgroup"
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	cur := strings.TrimSpace(strings.TrimPrefix(string(b), "0::"))
	top := base + cur
	daemon := top + "/asi-daemon"
	runs := top + "/asi"
	for _, d := range []string{daemon, runs} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	if cur != "/" {
		if err := os.WriteFile(daemon+"/cgroup.procs", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(top+"/cgroup.subtree_control", []byte("+memory +pids"), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(runs+"/cgroup.subtree_control", []byte("+memory +pids"), 0o644); err != nil {
		return "", err
	}
	return runs, nil
}
