//go:build !linux

package main

import (
	"errors"
	"net"
)

func listenVsock(uint32) (net.Listener, error) { return nil, errors.New("vsock needs Linux") }

func setupCgroups() (string, error) { return "", errors.New("cgroups need Linux") }
