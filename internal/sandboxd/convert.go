package sandboxd

import (
	sandboxdv1 "github.com/ashwinvijayakumar24/agent_sandbox_infra/gen/asi/sandboxd/v1"
	"github.com/ashwinvijayakumar24/agent_sandbox_infra/internal/sandbox"
)

// LimitsToProto converts limits for the wire.
func LimitsToProto(l sandbox.Limits) *sandboxdv1.Limits {
	return &sandboxdv1.Limits{
		WallS: l.WallS, CpuS: l.CPUS, MemoryMb: int32(l.MemoryMB), MaxProcs: int32(l.MaxProcs),
		MaxOutputBytes: int32(l.MaxOutputBytes), MaxFileBytes: l.MaxFileBytes,
		MaxOpenFiles: int32(l.MaxOpenFiles), Network: l.Network,
	}
}

// LimitsFromProto converts limits from the wire (nil means defaults).
func LimitsFromProto(p *sandboxdv1.Limits) sandbox.Limits {
	if p == nil {
		return sandbox.DefaultLimits()
	}
	return sandbox.Limits{
		WallS: p.WallS, CPUS: p.CpuS, MemoryMB: int(p.MemoryMb), MaxProcs: int(p.MaxProcs),
		MaxOutputBytes: int(p.MaxOutputBytes), MaxFileBytes: p.MaxFileBytes,
		MaxOpenFiles: int(p.MaxOpenFiles), Network: p.Network,
	}.WithDefaults()
}

// ResultToProto converts a result for the wire.
func ResultToProto(r sandbox.RunResult) *sandboxdv1.RunResult {
	out := &sandboxdv1.RunResult{
		TimedOut: r.TimedOut, Stdout: []byte(r.Stdout), Stderr: []byte(r.Stderr), WallS: r.WallS,
		StdoutTruncated: r.StdoutTruncated, StderrTruncated: r.StderrTruncated,
	}
	if r.ExitCode != nil {
		c := int32(*r.ExitCode)
		out.ExitCode = &c
	}
	return out
}

// ResultFromProto converts a result from the wire.
func ResultFromProto(p *sandboxdv1.RunResult) sandbox.RunResult {
	if p == nil {
		return sandbox.RunResult{}
	}
	r := sandbox.RunResult{
		TimedOut: p.TimedOut, Stdout: string(p.Stdout), Stderr: string(p.Stderr), WallS: p.WallS,
		StdoutTruncated: p.StdoutTruncated, StderrTruncated: p.StderrTruncated,
	}
	if p.ExitCode != nil {
		c := int(*p.ExitCode)
		r.ExitCode = &c
	}
	return r
}
