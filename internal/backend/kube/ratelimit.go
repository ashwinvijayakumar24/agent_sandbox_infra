package kube

import "k8s.io/client-go/rest"

// SetRateLimit sets the client-side request limit of cfg. qps 0 keeps what
// the config loader chose, which for controller-runtime is no limit at all
// (QPS -1); plain client-go would use 5 requests per second with bursts of
// 10. A burst of 0 means twice qps, at least 1.
func SetRateLimit(cfg *rest.Config, qps float64, burst int) {
	if qps == 0 {
		return
	}
	cfg.QPS = float32(qps)
	if burst <= 0 {
		burst = max(1, int(2*qps))
	}
	cfg.Burst = burst
}
