package proxycheck

import (
	"context"
	"time"
)

// Checker verifies a single proxy configuration.
type Checker interface {
	Check(ctx context.Context, cfg Config, target string) Result
}

// DefaultChecker performs the real handshake and enriches successful results
// with location data.
type DefaultChecker struct {
	Timeout time.Duration
	Geo     *GeoClient
}

// NewChecker builds a checker with the given per-check timeout (0 uses the
// package default) and an optional geo resolver.
func NewChecker(timeout time.Duration, geo *GeoClient) *DefaultChecker {
	return &DefaultChecker{Timeout: timeout, Geo: geo}
}

// Check runs the handshake and, when the proxy works, attaches geo info. Geo
// lookups never fail the check: a nil result just omits the location.
func (c *DefaultChecker) Check(ctx context.Context, cfg Config, target string) Result {
	result := c.CheckHandshake(ctx, cfg, target)
	if result.OK && c.Geo != nil {
		result.Geo = c.Geo.Lookup(ctx, cfg.Host)
	}
	return result
}

// CheckHandshake performs only the proxy handshake, leaving geo to the caller.
// CheckMany uses it so a whole batch shares one geolocation request.
func (c *DefaultChecker) CheckHandshake(ctx context.Context, cfg Config, target string) Result {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return Check(ctx, cfg, target, timeout)
}
