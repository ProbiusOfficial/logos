package api

import (
	"time"

	"logos/internal/model"
	"logos/internal/store"
)

// seedDemo writes the §6 demo dataset: four sessions, three tunnels and eight
// services, all persisted as stopped/unknown so nothing is reported running.
func (c *Core) seedDemo() error {
	now := time.Now().UnixMilli()

	sessions := []model.Session{
		{
			ID:           "s-web01",
			Name:         "web-01",
			URL:          "http://10.10.20.14/shell.php",
			Lang:         "php",
			Kind:         "webshell",
			Payload:      "logos",
			Param:        "lgs",
			Password:     "Logos_2026_9f2c",
			Encode:       "raw",
			Group:        "内网靶场 04",
			State:        "online",
			Capabilities: []string{"exec", "file", "tunnel", "svc"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "s-web02",
			Name:         "web-02",
			URL:          "http://10.10.20.22/shell.jsp",
			Lang:         "jsp",
			Kind:         "webshell",
			Payload:      "jsp_raw",
			Param:        "lgs",
			Encode:       "raw",
			Group:        "内网靶场 04",
			State:        "online",
			Capabilities: []string{"exec", "file"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "s-cache03",
			Name:         "cache-03",
			URL:          "http://10.10.20.31/shell.php",
			Lang:         "php",
			Kind:         "webshell",
			Payload:      "mini_base64",
			Param:        "lgs",
			Password:     "cache_key",
			Encode:       "base64",
			Group:        "内网靶场 04",
			State:        "degraded",
			Capabilities: []string{"exec", "file"},
			CreatedAt:    now,
			UpdatedAt:    now,
		},
		{
			ID:           "rev-demo",
			Name:         "10.10.30.8",
			URL:          "10.10.30.8",
			Lang:         "shell",
			Kind:         "reverse",
			Payload:      "reverse",
			State:        "online",
			Capabilities: []string{"exec", "pty"},
			Group:        "内网靶场 04",
			CreatedAt:    now,
			UpdatedAt:    now,
			Extra: map[string]string{
				"tunnelId": "tun-listen1",
				"connId":   "demo",
				"remote":   "10.10.30.8:51234",
			},
		},
	}
	for _, s := range sessions {
		if err := c.store.Put(store.ColSessions, s.ID, s); err != nil {
			return err
		}
	}

	tunnels := []model.Tunnel{
		{
			ID:         "tun-socks1",
			Name:       "SOCKS5 :1080 → 10.10.30.0/24",
			Kind:       "socks5",
			SessionID:  "s-web01",
			ListenAddr: "127.0.0.1:1080",
			State:      "stopped",
			CreatedAt:  now,
			Extra:      map[string]string{"cidr": "10.10.30.0/24"},
		},
		{
			ID:         "tun-fwd1",
			Name:       "FWD :13306 → 10.10.30.5:3306",
			Kind:       "forward",
			SessionID:  "rev-demo",
			ListenAddr: "127.0.0.1:13306",
			TargetAddr: "10.10.30.5:3306",
			State:      "stopped",
			CreatedAt:  now,
		},
		{
			ID:         "tun-listen1",
			Name:       "反向监听 :4455",
			Kind:       "listen",
			SessionID:  "",
			ListenAddr: "0.0.0.0:4455",
			State:      "stopped",
			CreatedAt:  now,
		},
	}
	for _, t := range tunnels {
		if err := c.store.Put(store.ColTunnels, t.ID, t); err != nil {
			return err
		}
	}

	services := []model.ServiceConn{
		{
			ID: "svc-redis", Name: "redis-cache", Type: "redis",
			Host: "10.10.30.5", Port: 6379, Auth: "password", Password: "redispass",
		},
		{
			ID: "svc-mysql", Name: "mysql-main", Type: "mysql",
			Host: "10.10.30.5", Port: 3306, Auth: "password", Username: "root", Password: "root123",
		},
		{
			ID: "svc-ftp", Name: "ftp-files", Type: "ftp",
			Host: "10.10.20.22", Port: 21, Auth: "password", Username: "ftp", Password: "ftp",
		},
		{
			ID: "svc-smb", Name: "smb-share", Type: "smb",
			Host: "10.10.30.8", Port: 445, Auth: "none", Username: "guest",
		},
		{
			ID: "svc-ssh", Name: "ssh-gateway", Type: "ssh",
			Host: "10.10.30.8", Port: 22, Auth: "password", Username: "dev", Password: "dev",
		},
		{
			ID: "svc-memcached", Name: "memcached-01", Type: "memcached",
			Host: "10.10.30.5", Port: 11211, Auth: "none",
		},
		{
			ID: "svc-mongodb", Name: "mongodb-01", Type: "mongodb",
			Host: "10.10.30.5", Port: 27017, Auth: "none",
		},
		{
			ID: "svc-elasticsearch", Name: "elasticsearch-01", Type: "elasticsearch",
			Host: "10.10.30.5", Port: 9200, Auth: "none",
		},
	}
	for _, svc := range services {
		svc.State = "unknown"
		svc.CreatedAt = now
		svc.UpdatedAt = now
		if err := c.store.Put(store.ColServices, svc.ID, svc); err != nil {
			return err
		}
	}

	c.auditEvent("system", "seed", "", "演示数据已载入", true, nil)
	return nil
}
