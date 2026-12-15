package tunnel

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"logos/internal/model"
)

// Preflight validates a tunnel request without persisting it. Probe failures
// (bad parameters, unavailable port, unreachable target) are reported as
// TestResult{OK:false}; the returned error is always nil.
func (m *Manager) Preflight(req model.TunnelRequest) (model.TestResult, error) {
	start := time.Now()
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	fail := func(msg string) (model.TestResult, error) {
		return model.TestResult{
			OK:        false,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   msg,
		}, nil
	}
	pass := func(msg string) (model.TestResult, error) {
		return model.TestResult{
			OK:        true,
			LatencyMs: time.Since(start).Milliseconds(),
			Message:   msg,
		}, nil
	}

	if err := validateUpstream(req.Upstream); err != nil {
		return fail(err.Error())
	}

	switch kind {
	case "socks5", "listen":
		addr := normalizeListenAddr(req.ListenAddr)
		if addr == "" {
			if kind == "socks5" {
				addr = "127.0.0.1:1080"
			} else {
				addr = "0.0.0.0:4455"
			}
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fail(fmt.Sprintf("listen %s: %v", addr, err))
		}
		_ = ln.Close()
		return pass("listen addr available")

	case "forward":
		target := strings.TrimSpace(req.TargetAddr)
		if target == "" {
			return fail("targetAddr is required for forward tunnel")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := dialTarget(ctx, req.Upstream, target, 3*time.Second)
		if err != nil {
			return fail(fmt.Sprintf("dial target %s: %v", target, err))
		}
		_ = conn.Close()
		return pass("target reachable")

	default:
		return fail(fmt.Sprintf("unsupported tunnel kind %q", kind))
	}
}
