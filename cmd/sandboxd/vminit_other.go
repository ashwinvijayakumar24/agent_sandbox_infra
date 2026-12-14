//go:build !linux

package main

import (
	"fmt"
	"os"
)

// vmInit is Linux only: it is the init process of a Firecracker guest.
func vmInit(_ []string, _ string, _, _ int) {
	fmt.Fprintln(os.Stderr, "--vm-init is only supported on Linux")
	os.Exit(2)
}
