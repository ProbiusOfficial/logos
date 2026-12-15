package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
)

// handleForward dials the tunnel target for one accepted local connection and
// relays bytes bidirectionally.
func (m *Manager) handleForward(live *liveTunnel, c net.Conn) error {
	target := strings.TrimSpace(live.tunnel.TargetAddr)
	if target == "" {
		return errors.New("tunnel: forward requires targetAddr")
	}
	dialCtx, cancel := context.WithTimeout(live.ctx, dialTimeout)
	remote, err := dialTarget(dialCtx, live.tunnel.Upstream, target, dialTimeout)
	cancel()
	if err != nil {
		return fmt.Errorf("forward: dial %s: %w", target, err)
	}
	if !m.trackConn(live, remote) {
		_ = remote.Close()
		return nil
	}
	defer m.untrackConn(live, remote)
	defer remote.Close()
	relay(c, remote)
	return nil
}

// relay copies bytes in both directions until both sides are done or either
// side fails; it closes both connections before returning.
func relay(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		copyOneWay(b, a)
	}()
	go func() {
		defer wg.Done()
		copyOneWay(a, b)
	}()
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

func copyOneWay(dst, src net.Conn) {
	_, err := io.Copy(dst, src)
	if err == nil {
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
			return
		}
	}
	_ = dst.Close()
	_ = src.Close()
}
