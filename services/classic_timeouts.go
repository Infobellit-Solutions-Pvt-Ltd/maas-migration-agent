package services

import "time"

// A slow VPN may need longer to reach IBM. Source probes still have their own
// 15-second bound; these budgets apply to cloud lookup and the whole batch.
const (
	classicLookupTimeout   = 120 * time.Second
	classicPrecheckTimeout = 240 * time.Second
)
