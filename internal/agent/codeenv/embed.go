// Package codeenv is a Go port of the RL repo's multi-turn "write, test, fix"
// coding episode and its nonce-verified grader, so asi can run the RL repo's
// coding eval and get the same task.
//
// Source of truth (read-only, never modified from here):
//
//	repo:   https://github.com/ashwinvijayakumar24/rl-post-training-systems
//	commit: 0866e8dedb39aaaade7f68bdcd8f27e32f15aaf1 (adf154b since that repo's
//	        history was rewritten)
//	files:  pts/envs/code_env.py   (make_prompt, parse_action, CodeEpisode, rewards)
//	        pts/sandbox/grading.py (harness_request, default_limits, grade, format_feedback)
//	        pts/sandbox/_harness.py, pts/sandbox/_runner.py (copied verbatim below)
//	        pts/rollout/agentic.py (episode_seed, turn_seed)
//
// _harness.py and _runner.py in this directory are byte-for-byte copies of
// the RL repo's files at that commit (sha256 c0abcc19… and 800c5158…). They
// are sent to the sandbox as text, never imported, exactly as grading.py
// does. Do not edit them: the golden vectors in testdata/vectors.json embed
// the runner source inside harness requests, so any edit fails the tests.
// To update, copy the files again, regenerate the vectors with
// scripts/analysis/gen_codeenv_vectors.py, and update the commit above.
package codeenv

import _ "embed"

// HarnessSrc is the trusted grading harness, run as `python -I -B -c HarnessSrc`.
//
//go:embed _harness.py
var HarnessSrc string

// RunnerSrc is the untrusted-side test runner the harness starts per test.
//
//go:embed _runner.py
var RunnerSrc string
