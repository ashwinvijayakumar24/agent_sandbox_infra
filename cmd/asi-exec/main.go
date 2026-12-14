// Command asi-exec runs one command in the sandboxd at an address and prints
// its output, for checking a single sandbox by hand or from a script.
//
//	asi-exec --addr fcvsock:///tmp/vm/v.sock:7000 -- python3 -c 'print(1)'
//
// It exits with the command's exit code (1 if the command never started or
// was killed by a signal).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"connectrpc.com/connect"

	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandboxd"
)

func main() {
	addr := flag.String("addr", "", "sandboxd address: tcp://, unix://, vsock:// or fcvsock://")
	timeout := flag.Duration("timeout", 30*time.Second, "overall timeout")
	flag.Parse()
	if *addr == "" || flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: asi-exec --addr ADDR -- CMD [ARGS...]")
		os.Exit(2)
	}
	c, err := sandboxd.NewClient(*addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	resp, err := c.Run(ctx, connect.NewRequest(&sandboxdv1.RunRequest{Cmd: flag.Args()}))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	r := resp.Msg.GetResult()
	_, _ = os.Stdout.Write(r.GetStdout())
	_, _ = os.Stderr.Write(r.GetStderr())
	if r.ExitCode == nil || r.GetExitCode() < 0 {
		os.Exit(1)
	}
	os.Exit(int(r.GetExitCode()))
}
