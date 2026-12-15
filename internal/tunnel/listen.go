package tunnel

import (
	"fmt"
	"net"
	"strings"
)

// acceptListen accepts inbound reverse-shell connections for a listen tunnel.
func (m *Manager) acceptListen(live *liveTunnel) {
	defer live.wg.Done()
	for {
		c, err := live.ln.Accept()
		if err != nil {
			if m.isClosed(live) {
				return
			}
			m.setLastErr(live, err)
			return
		}
		m.handleAcceptedReverse(live, c)
	}
}

func (m *Manager) handleAcceptedReverse(live *liveTunnel, c net.Conn) {
	remote := ""
	if a := c.RemoteAddr(); a != nil {
		remote = a.String()
	}

	m.mu.Lock()
	if live.closed {
		m.mu.Unlock()
		_ = c.Close()
		return
	}
	m.seq++
	cid := fmt.Sprintf("c%d", m.seq)
	rc := &reverseConn{id: cid, tunnelID: live.id, conn: c}
	live.conns[c] = struct{}{}
	live.reverse[cid] = rc
	live.active++
	m.conns[cid] = rc
	live.wg.Add(1)
	tunnelID := live.id
	listenAddr := live.listenAddr
	notify := m.notify
	m.mu.Unlock()

	// Notify without holding Manager.mu so callbacks may call back into the
	// manager (Status/WriteConn/...) without deadlocking.
	if notify != nil {
		notify("reverse", "connected", remote, true, map[string]any{
			"tunnelId":   tunnelID,
			"connID":     cid,
			"remote":     remote,
			"listenAddr": listenAddr,
		})
	}
	go m.readReverse(live, rc, cid, tunnelID)
}

func (m *Manager) readReverse(live *liveTunnel, rc *reverseConn, cid, tunnelID string) {
	done := false
	defer func() {
		if !done {
			live.wg.Done()
		}
	}()

	buf := make([]byte, 4096)
	filter := NewStableOutputFilter(cid, m.dispatchStableFrame)
	for {
		n, err := rc.conn.Read(buf)
		if n > 0 {
			if out := filter.Feed(buf[:n]); len(out) > 0 {
				m.emit("terminal", "output", "", true, map[string]any{
					"tunnelId": tunnelID,
					"connID":   cid,
					"output":   string(out),
				})
			}
		}
		if err != nil {
			break
		}
	}

	rc.close()
	m.mu.Lock()
	delete(live.conns, rc.conn)
	delete(live.reverse, cid)
	if live.active > 0 {
		live.active--
	}
	if m.conns[cid] == rc {
		delete(m.conns, cid)
	}
	m.mu.Unlock()

	live.wg.Done()
	done = true
	m.emit("reverse", "disconnected", "", false, map[string]any{
		"tunnelId": tunnelID,
		"connID":   cid,
	})
}

// normalizeListenAddr keeps simple validation near listener creation.
func normalizeListenAddr(addr string) string {
	return strings.TrimSpace(addr)
}
