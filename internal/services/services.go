// Package services implements real protocol clients for the internal-network
// services Logos can reach (Redis, MySQL, FTP, SSH, Memcached, Elasticsearch)
// and TCP connectivity probes for the remaining types (SMB, MongoDB, generic).
//
// Every network operation routes through dialerFor, which honours an optional
// SOCKS5 proxy configured in ServiceConn.Extra["proxy"].
package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"logos/internal/model"
)

const (
	// callTimeout bounds a single Call operation unless the caller's context
	// already carries an earlier deadline.
	callTimeout = 25 * time.Second
	// testTimeout bounds a connectivity/auth probe.
	testTimeout = 15 * time.Second

	// unsupportedMessage is returned for protocols that only have TCP probing
	// in this release (SMB, MongoDB, generic, unknown types). It never fakes
	// a successful protocol response.
	unsupportedMessage = "该服务首版仅支持连通性探测，完整客户端将在后续版本或插件中提供"
)

// Manager dispatches service operations against stored connections.
type Manager struct{}

// NewManager creates a service manager.
func NewManager() *Manager { return &Manager{} }

// normalizeType lower-cases the service type and folds common aliases.
func normalizeType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	switch t {
	case "":
		return "generic"
	case "es", "elastic":
		return "elasticsearch"
	case "mongo":
		return "mongodb"
	case "memcache":
		return "memcached"
	}
	return t
}

// withTimeout derives a context bounded by d, keeping an earlier parent
// deadline intact. A nil ctx is treated as context.Background().
func withTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) <= d {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// wrapCtxErr turns raw context failures into concise Chinese messages while
// leaving protocol errors untouched.
func wrapCtxErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("操作超时: %w", err)
	}
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("操作已取消: %w", err)
	}
	return err
}

// Call executes a service operation.
func (m *Manager) Call(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (model.ServiceResult, error) {
	start := time.Now()
	ctx, cancel := withTimeout(ctx, callTimeout)
	defer cancel()

	op = strings.ToLower(strings.TrimSpace(op))
	if op == "" {
		return model.ServiceResult{}, errors.New("缺少操作名称 op")
	}
	typ := normalizeType(conn.Type)

	var (
		data map[string]any
		err  error
	)
	if op == "ping" {
		data, err = pingService(ctx, conn, typ)
	} else {
		switch typ {
		case "redis":
			data, err = redisCall(ctx, conn, op, params)
		case "mysql":
			data, err = mysqlCall(ctx, conn, op, params)
		case "ftp":
			data, err = ftpCall(ctx, conn, op, params)
		case "ssh":
			data, err = sshCall(ctx, conn, op, params)
		case "memcached":
			data, err = memcachedCall(ctx, conn, op, params)
		case "elasticsearch":
			data, err = elasticsearchCall(ctx, conn, op, params)
		default:
			// SMB / MongoDB / generic and any type without a protocol client:
			// declare the limitation explicitly instead of faking success.
			err = errors.New(unsupportedMessage)
		}
	}
	if err != nil {
		return model.ServiceResult{}, wrapCtxErr(err)
	}
	if data == nil {
		data = map[string]any{}
	}
	return model.ServiceResult{
		OK:         true,
		Data:       data,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// Test checks connectivity and authentication for a connection. Connection
// failures are reported through TestResult{OK:false} with a nil error, per
// the Logos contract.
func (m *Manager) Test(ctx context.Context, conn model.ServiceConn) (model.TestResult, error) {
	start := time.Now()
	ctx, cancel := withTimeout(ctx, testTimeout)
	defer cancel()

	typ := normalizeType(conn.Type)
	msg, err := testService(ctx, conn, typ)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return model.TestResult{OK: false, LatencyMs: latency, Message: err.Error()}, nil
	}
	if msg == "" {
		msg = "ok"
	}
	return model.TestResult{OK: true, LatencyMs: latency, Message: msg}, nil
}

func testService(ctx context.Context, conn model.ServiceConn, typ string) (string, error) {
	switch typ {
	case "redis":
		return testRedis(ctx, conn)
	case "mysql":
		return testMySQL(ctx, conn)
	case "ftp":
		return testFTP(ctx, conn)
	case "ssh":
		return testSSH(ctx, conn)
	case "memcached":
		return testMemcached(ctx, conn)
	case "elasticsearch":
		return testElasticsearch(ctx, conn)
	default:
		// SMB, MongoDB, generic and any other service type: TCP probe + banner.
		if err := probeTCP(ctx, conn, typ, true); err != nil {
			return "", err
		}
		return "tcp connected", nil
	}
}

// pingService performs a protocol-level probe when a real client exists and
// falls back to a TCP probe otherwise.
func pingService(ctx context.Context, conn model.ServiceConn, typ string) (map[string]any, error) {
	switch typ {
	case "redis":
		return redisPing(ctx, conn)
	case "mysql":
		return mysqlPing(ctx, conn)
	case "ftp":
		if _, err := ftpConnect(ctx, conn); err != nil {
			return nil, err
		}
		return map[string]any{"message": "ftp login ok"}, nil
	case "ssh":
		client, cleanup, err := sshConnect(ctx, conn)
		if err != nil {
			return nil, err
		}
		_ = client
		cleanup()
		return map[string]any{"message": "ok"}, nil
	case "memcached":
		if _, err := memcachedVersion(ctx, conn); err != nil {
			return nil, err
		}
		return map[string]any{"message": "tcp connected"}, nil
	case "elasticsearch":
		if _, err := elasticsearchHealth(ctx, conn); err != nil {
			return nil, err
		}
		return map[string]any{"message": "tcp connected"}, nil
	default:
		if err := probeTCP(ctx, conn, typ, true); err != nil {
			return nil, err
		}
		return map[string]any{"message": "tcp connected"}, nil
	}
}
