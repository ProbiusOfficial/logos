package services

import (
	"context"
	"fmt"
	"time"

	"logos/internal/model"
)

// probeTCP verifies TCP reachability (optionally via the SOCKS5 proxy) and,
// when readBanner is true, reads a short banner if the peer sends one. It is
// used for SMB, MongoDB, generic and any service type without a real protocol
// client in this release.
func probeTCP(ctx context.Context, conn model.ServiceConn, typ string, readBanner bool) error {
	addr, err := serviceAddr(conn, typ)
	if err != nil {
		return err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return err
	}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("TCP 连接失败: %w", err)
	}
	defer c.Close()
	if readBanner {
		dl := time.Now().Add(120 * time.Millisecond)
		if ctxDL, ok := ctx.Deadline(); ok && ctxDL.Before(dl) {
			dl = ctxDL
		}
		_ = c.SetReadDeadline(dl)
		buf := make([]byte, 256)
		_, _ = c.Read(buf)
	}
	return nil
}
