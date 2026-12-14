package codeenv

import (
	"crypto/sha512"
	"encoding/binary"
	"strconv"
)

// Per-request sampling seeds, derived exactly as the RL repo derives them
// (pts.rollout.agentic.episode_seed and turn_seed, and the group seed in
// pts.train.code_task.run_eval_episodes). Sending the same seed with the
// same prompt to the same vLLM build gives the same sample, so asi's first
// turn of each episode can match the RL repo's token for token.

// GroupSeed is the seed run_eval_episodes gives problem idx of split number
// splitIdx (0 for eval_id, 1 for eval_ood, 2 for the canaries).
func GroupSeed(seed, splitIdx, idx int64) int64 {
	return seed*1_000_003 + splitIdx*100_003 + idx
}

// EpisodeSeed is episode_seed: (group_seed * 1024 + j) mod 2**62.
func EpisodeSeed(groupSeed int64, j int) int64 {
	// Python's % on big integers equals masking the two's-complement value,
	// because 2**62 is a power of two.
	return int64((uint64(groupSeed)*1024 + uint64(j)) & (1<<62 - 1))
}

// TurnSeed is turn_seed: random.Random(f"{ep_seed}:{turn}").getrandbits(62).
func TurnSeed(epSeed int64, turn int) int64 {
	mt := newPyRandom(strconv.FormatInt(epSeed, 10) + ":" + strconv.Itoa(turn))
	lo := uint64(mt.next())
	hi := uint64(mt.next() >> 2) // the top word keeps 30 of its 32 bits
	return int64(lo | hi<<32)
}

// mt19937 is CPython's Mersenne Twister (_randommodule.c).
type mt19937 struct {
	mt  [624]uint32
	idx int
}

// newPyRandom seeds like random.seed(s) for a str (version 2): the integer
// int.from_bytes(s + sha512(s)) split into 32-bit words, least significant
// first, fed to init_by_array.
func newPyRandom(s string) *mt19937 {
	b := []byte(s)
	h := sha512.Sum512(b)
	b = append(b, h[:]...)
	// strip leading zero bytes: they do not change the integer's value
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	n := (len(b) + 3) / 4
	if n == 0 {
		n = 1
	}
	key := make([]uint32, n)
	padded := make([]byte, n*4)
	copy(padded[n*4-len(b):], b)
	for i := 0; i < n; i++ {
		// word i (least significant first) is the i-th 4-byte group from the end
		key[i] = binary.BigEndian.Uint32(padded[(n-1-i)*4:])
	}
	r := &mt19937{}
	r.initByArray(key)
	return r
}

func (r *mt19937) initGenrand(s uint32) {
	r.mt[0] = s
	for i := 1; i < 624; i++ {
		r.mt[i] = 1812433253*(r.mt[i-1]^(r.mt[i-1]>>30)) + uint32(i)
	}
	r.idx = 624
}

func (r *mt19937) initByArray(key []uint32) {
	r.initGenrand(19650218)
	i, j := 1, 0
	k := len(key)
	if k < 624 {
		k = 624
	}
	for ; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1664525)) + key[j] + uint32(j)
		i++
		j++
		if i >= 624 {
			r.mt[0] = r.mt[623]
			i = 1
		}
		if j >= len(key) {
			j = 0
		}
	}
	for k = 623; k > 0; k-- {
		r.mt[i] = (r.mt[i] ^ ((r.mt[i-1] ^ (r.mt[i-1] >> 30)) * 1566083941)) - uint32(i)
		i++
		if i >= 624 {
			r.mt[0] = r.mt[623]
			i = 1
		}
	}
	r.mt[0] = 0x80000000
}

func (r *mt19937) next() uint32 {
	const upper, lower = 0x80000000, 0x7fffffff
	mag := [2]uint32{0, 0x9908b0df}
	if r.idx >= 624 {
		var kk int
		for kk = 0; kk < 624-397; kk++ {
			y := (r.mt[kk] & upper) | (r.mt[kk+1] & lower)
			r.mt[kk] = r.mt[kk+397] ^ (y >> 1) ^ mag[y&1]
		}
		for ; kk < 623; kk++ {
			y := (r.mt[kk] & upper) | (r.mt[kk+1] & lower)
			r.mt[kk] = r.mt[kk+(397-624)] ^ (y >> 1) ^ mag[y&1]
		}
		y := (r.mt[623] & upper) | (r.mt[0] & lower)
		r.mt[623] = r.mt[396] ^ (y >> 1) ^ mag[y&1]
		r.idx = 0
	}
	y := r.mt[r.idx]
	r.idx++
	y ^= y >> 11
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= y >> 18
	return y
}
