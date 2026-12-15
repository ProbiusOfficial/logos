// Package deps pins the third-party protocol libraries used by Logos so the
// module graph and go.sum are resolved up front in offline build environments.
package deps

import (
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/gorilla/websocket"
	_ "github.com/jlaffaye/ftp"
	_ "github.com/redis/go-redis/v9"
	_ "golang.org/x/crypto/ssh"
	_ "golang.org/x/net/proxy"
)
