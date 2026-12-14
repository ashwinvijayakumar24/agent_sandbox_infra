package eval

import "math/bits"

// A port of the parts of NumPy's random module that the RL repo's bootstrap
// uses: np.random.default_rng(seed) (SeedSequence feeding PCG64) and
// Generator.integers(0, n). With the same seed this draws exactly the same
// numbers as NumPy, so asi's bootstrap resamples the same problems as
// pts.eval.bootstrap.resample_weights (checked against recorded draws in
// the golden vectors).

const (
	ssInitA    = 0x43b0d7e5
	ssMultA    = 0x931e8875
	ssInitB    = 0x8b51f9dd
	ssMultB    = 0x58f38ded
	ssMixMultL = 0xca01f9dd
	ssMixMultR = 0x4973f715
	ssXShift   = 16
	ssPoolSize = 4
)

// seedSequencePool is SeedSequence(entropy=seed).pool.
func seedSequencePool(seed uint64) [ssPoolSize]uint32 {
	// _int_to_uint32_array: little-endian 32-bit words, [0] for zero
	var ent []uint32
	if seed == 0 {
		ent = []uint32{0}
	}
	for s := seed; s > 0; s >>= 32 {
		ent = append(ent, uint32(s))
	}
	hashConst := uint32(ssInitA)
	hashmix := func(v uint32) uint32 {
		v ^= hashConst
		hashConst *= ssMultA
		v *= hashConst
		v ^= v >> ssXShift
		return v
	}
	mix := func(x, y uint32) uint32 {
		r := ssMixMultL*x - ssMixMultR*y
		r ^= r >> ssXShift
		return r
	}
	var pool [ssPoolSize]uint32
	for i := 0; i < ssPoolSize; i++ {
		if i < len(ent) {
			pool[i] = hashmix(ent[i])
		} else {
			pool[i] = hashmix(0)
		}
	}
	for src := 0; src < ssPoolSize; src++ {
		for dst := 0; dst < ssPoolSize; dst++ {
			if src != dst {
				pool[dst] = mix(pool[dst], hashmix(pool[src]))
			}
		}
	}
	for src := ssPoolSize; src < len(ent); src++ {
		for dst := 0; dst < ssPoolSize; dst++ {
			pool[dst] = mix(pool[dst], hashmix(ent[src]))
		}
	}
	return pool
}

// generateState64 is SeedSequence.generate_state(n, np.uint64).
func generateState64(pool [ssPoolSize]uint32, n int) []uint64 {
	words := make([]uint32, 2*n)
	hashConst := uint32(ssInitB)
	for i := range words {
		v := pool[i%ssPoolSize]
		v ^= hashConst
		hashConst *= ssMultB
		v *= hashConst
		v ^= v >> ssXShift
		words[i] = v
	}
	out := make([]uint64, n)
	for i := range out {
		out[i] = uint64(words[2*i]) | uint64(words[2*i+1])<<32
	}
	return out
}

// pcg64 is NumPy's PCG64 (XSL-RR output on a 128-bit LCG) with its
// buffered 32-bit draws.
type pcg64 struct {
	stateHi, stateLo uint64
	incHi, incLo     uint64
	hasU32           bool
	u32              uint32
}

const (
	pcgMultHi = 0x2360ed051fc65da4
	pcgMultLo = 0x4385df649fccf645
)

// newPCG64 is np.random.default_rng(seed)'s bit generator.
func newPCG64(seed uint64) *pcg64 {
	v := generateState64(seedSequencePool(seed), 4)
	// initstate = v0 << 64 | v1, initseq = v2 << 64 | v3
	g := &pcg64{}
	g.incHi = v[2]<<1 | v[3]>>63
	g.incLo = v[3]<<1 | 1
	g.step()
	var c uint64
	g.stateLo, c = bits.Add64(g.stateLo, v[1], 0)
	g.stateHi, _ = bits.Add64(g.stateHi, v[0], c)
	g.step()
	return g
}

func (g *pcg64) step() {
	// state = state * MULT + inc (mod 2**128)
	hi, lo := bits.Mul64(g.stateLo, pcgMultLo)
	hi += g.stateHi*pcgMultLo + g.stateLo*pcgMultHi
	var c uint64
	lo, c = bits.Add64(lo, g.incLo, 0)
	hi, _ = bits.Add64(hi, g.incHi, c)
	g.stateHi, g.stateLo = hi, lo
}

func (g *pcg64) next64() uint64 {
	g.step()
	return bits.RotateLeft64(g.stateHi^g.stateLo, -int(g.stateHi>>58))
}

func (g *pcg64) next32() uint32 {
	if g.hasU32 {
		g.hasU32 = false
		return g.u32
	}
	v := g.next64()
	g.hasU32 = true
	g.u32 = uint32(v >> 32)
	return uint32(v)
}

// intn is one draw of Generator.integers(0, n) (int64 dtype, n <= 2**32):
// Lemire's bounded method on 32-bit draws, as NumPy does for ranges that
// fit in 32 bits.
func (g *pcg64) intn(n uint64) uint64 {
	rng := n - 1
	switch {
	case rng == 0:
		return 0
	case rng == 0xffffffff:
		return uint64(g.next32())
	case rng < 0xffffffff:
		excl := uint32(rng) + 1
		m := uint64(g.next32()) * uint64(excl)
		left := uint32(m)
		if left < excl {
			threshold := (0xffffffff - uint32(rng)) % excl
			for left < threshold {
				m = uint64(g.next32()) * uint64(excl)
				left = uint32(m)
			}
		}
		return m >> 32
	}
	return g.intn64(rng)
}

// intn64 is NumPy's 64-bit Lemire path for ranges wider than 32 bits.
func (g *pcg64) intn64(rng uint64) uint64 {
	if rng == ^uint64(0) {
		return g.next64()
	}
	excl := rng + 1
	hi, lo := bits.Mul64(g.next64(), excl)
	if lo < excl {
		threshold := (^uint64(0) - rng) % excl
		for lo < threshold {
			hi, lo = bits.Mul64(g.next64(), excl)
		}
	}
	return hi
}
