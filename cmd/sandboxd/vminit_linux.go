//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"syscall"
)

// vmInit runs when sandboxd is the init process of a Firecracker guest
// (kernel boot args "init=/usr/local/bin/sandboxd -- --vm-init ...").
//
// The root filesystem is read-only, so it first mounts what a running
// system needs: /proc, /sys, cgroup v2, and memory-backed /tmp, /run and
// /work (the session directory, owned by the sandbox user). Then it starts
// sandboxd again as its child, without --vm-init and with
// --pod-pid-namespace, and stays behind as PID 1 doing only one job:
// reaping every process that exits, including orphans of sandboxed code.
// sandboxd itself does not reap orphans, so without this zombies would pile
// up until the guest ran out of PIDs. Because PID 1 is this reaper and
// everything else in the guest belongs to the sandbox, the child's Reset may
// kill every process except itself and PID 1, which is what
// --pod-pid-namespace means. When the child exits, the guest reboots, which
// makes Firecracker exit, so the host sees the sandbox die.
func vmInit(args []string, sandboxUser string, workMB, tmpMB int) {
	if os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "--vm-init: not PID 1; refusing to mount over this system")
		os.Exit(2)
	}
	if err := vmMounts(sandboxUser, workMB, tmpMB); err != nil {
		fmt.Fprintln(os.Stderr, "vm-init mounts:", err)
		vmHalt()
	}
	child := []string{"--pod-pid-namespace"}
	for _, a := range args {
		if a != "--vm-init" && a != "-vm-init" {
			child = append(child, a)
		}
	}
	cmd := exec.Command("/proc/self/exe", child...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "vm-init start:", err)
		vmHalt()
	}
	for {
		var ws syscall.WaitStatus
		pid, err := syscall.Wait4(-1, &ws, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err != nil || pid == cmd.Process.Pid {
			fmt.Fprintf(os.Stderr, "vm-init: sandboxd exited (%v, %v); rebooting\n", ws, err)
			vmHalt()
		}
	}
}

func vmMounts(sandboxUser string, workMB, tmpMB int) error {
	type m struct {
		src, dst, fstype, data string
		flags                  uintptr
	}
	nodev := uintptr(syscall.MS_NOSUID | syscall.MS_NODEV)
	mounts := []m{
		{"proc", "/proc", "proc", "", nodev | syscall.MS_NOEXEC},
		{"sysfs", "/sys", "sysfs", "", nodev | syscall.MS_NOEXEC},
		{"cgroup2", "/sys/fs/cgroup", "cgroup2", "", nodev | syscall.MS_NOEXEC},
		{"tmpfs", "/run", "tmpfs", "mode=0755,size=16m", nodev},
		{"tmpfs", "/tmp", "tmpfs", fmt.Sprintf("mode=1777,size=%dm", tmpMB), nodev},
		{"tmpfs", "/work", "tmpfs", fmt.Sprintf("mode=0755,size=%dm", workMB), nodev},
	}
	// The kernel mounts devtmpfs on /dev itself (CONFIG_DEVTMPFS_MOUNT);
	// mount it here only if it did not.
	if _, err := os.Stat("/dev/null"); err != nil {
		mounts = slices.Insert(mounts, 0, m{"devtmpfs", "/dev", "devtmpfs", "", syscall.MS_NOSUID})
	}
	for _, x := range mounts {
		if err := syscall.Mount(x.src, x.dst, x.fstype, x.flags, x.data); err != nil {
			return fmt.Errorf("mount %s on %s: %w", x.fstype, x.dst, err)
		}
	}
	if sandboxUser == "" {
		return nil
	}
	u, err := user.Lookup(sandboxUser)
	if err != nil {
		return fmt.Errorf("sandbox user %q: %w", sandboxUser, err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return os.Chown("/work", uid, gid)
}

// vmHalt reboots the guest. Firecracker treats a guest reboot as the end of
// the VM and exits (boot args include reboot=k).
func vmHalt() {
	syscall.Sync()
	_ = syscall.Reboot(syscall.LINUX_REBOOT_CMD_RESTART)
	select {}
}
