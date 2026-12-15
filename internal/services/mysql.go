package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"

	"logos/internal/model"
)

const (
	mysqlMaxRows = 500
)

// mysqlNetSeq gives each MySQL connection attempt a unique registered network
// name so the driver uses our (optional) SOCKS5-aware dialer. A global name is
// removed once the attempt finishes.
var mysqlNetSeq atomic.Uint64

// withMySQL opens a MySQL connection for the duration of fn. The driver is
// configured through mysql.Config (safe DB name escaping via FormatDSN) with
// parseTime, allowNativePasswords, timeout/readTimeout as required by the
// contract. Custom TCP dialing is wired through mysql.RegisterDialContext.
func withMySQL(ctx context.Context, conn model.ServiceConn, database string, fn func(*sql.DB) error) error {
	addr, err := serviceAddr(conn, "mysql")
	if err != nil {
		return err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return err
	}

	netName := "logos-mysql-" + strconv.FormatUint(mysqlNetSeq.Add(1), 10)
	mysql.RegisterDialContext(netName, func(ctx context.Context, _ string) (net.Conn, error) {
		return d.DialContext(ctx, "tcp", addr)
	})
	defer mysql.DeregisterDialContext(netName)

	cfg := mysqlConnectionConfig(ctx, conn, database, netName, addr)
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return fmt.Errorf("打开 MySQL 连接失败: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("MySQL 连接失败: %w", err)
	}
	return fn(db)
}

// mysqlConnectionConfig builds the driver config. DBName is passed through
// mysql.Config so FormatDSN escapes it safely (no SQL identifier
// concatenation). The custom network name resolves to our SOCKS5-aware dialer.
func mysqlConnectionConfig(ctx context.Context, conn model.ServiceConn, database, netName, addr string) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.User = conn.Username
	cfg.Passwd = conn.Password
	cfg.Net = netName
	cfg.Addr = addr
	cfg.DBName = database
	cfg.ParseTime = true
	cfg.AllowNativePasswords = true
	cfg.MultiStatements = false
	dialTimeout := remainingTimeout(ctx, 8*time.Second)
	readTimeout := remainingTimeout(ctx, 20*time.Second)
	cfg.Timeout = dialTimeout
	cfg.ReadTimeout = readTimeout
	cfg.WriteTimeout = readTimeout
	return cfg
}

func mysqlCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	switch op {
	case "databases":
		return mysqlDatabases(ctx, conn)
	case "tables":
		return mysqlTables(ctx, conn, params)
	case "query":
		return mysqlQuery(ctx, conn, params)
	default:
		return nil, fmt.Errorf("mysql 不支持的操作: %s", op)
	}
}

func mysqlPing(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	err := withMySQL(ctx, conn, "", func(db *sql.DB) error {
		var one int
		if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
			return fmt.Errorf("MySQL ping 失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"message": "mysql ok"}, nil
}

func testMySQL(ctx context.Context, conn model.ServiceConn) (string, error) {
	version := ""
	err := withMySQL(ctx, conn, strings.TrimSpace(conn.Database), func(db *sql.DB) error {
		var v string
		if err := db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&v); err != nil {
			return fmt.Errorf("MySQL 版本查询失败: %w", err)
		}
		version = strings.TrimSpace(v)
		return nil
	})
	if err != nil {
		return "", err
	}
	if version == "" {
		return "mysql ok", nil
	}
	return "mysql ok · " + version, nil
}

func mysqlDatabases(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	dbs := make([]string, 0, 8)
	err := withMySQL(ctx, conn, "", func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SHOW DATABASES")
		if err != nil {
			return fmt.Errorf("MySQL 读取数据库列表失败: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return fmt.Errorf("MySQL 读取数据库名失败: %w", err)
			}
			dbs = append(dbs, name)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("MySQL 读取数据库列表失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"databases": dbs}, nil
}

func mysqlTables(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	dbName := strings.TrimSpace(paramStringDefault(params, "database", conn.Database))
	if dbName == "" {
		return nil, errors.New("缺少 database 参数")
	}
	tables := make([]string, 0, 16)
	// The database name is carried in mysql.Config.DBName (escaped by
	// FormatDSN), so SHOW TABLES runs against the selected schema without
	// string-concatenating an identifier into SQL.
	err := withMySQL(ctx, conn, dbName, func(db *sql.DB) error {
		rows, err := db.QueryContext(ctx, "SHOW TABLES")
		if err != nil {
			return fmt.Errorf("MySQL 读取表列表失败: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				return fmt.Errorf("MySQL 读取表名失败: %w", err)
			}
			tables = append(tables, name)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("MySQL 读取表列表失败: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"tables": tables}, nil
}

// isQueryStatement reports whether sqlText is expected to yield a result set.
// Anything else is executed with ExecContext so RowsAffected is available.
func isQueryStatement(sqlText string) bool {
	s := strings.TrimSpace(sqlText)
	for {
		switch {
		case strings.HasPrefix(s, "("):
			s = strings.TrimSpace(s[1:])
		case strings.HasPrefix(s, "/*"):
			end := strings.Index(s, "*/")
			if end < 0 {
				return false
			}
			s = strings.TrimSpace(s[end+2:])
		case strings.HasPrefix(s, "--"), strings.HasPrefix(s, "#"):
			if nl := strings.IndexAny(s, "\r\n"); nl >= 0 {
				s = strings.TrimSpace(s[nl+1:])
			} else {
				return false
			}
		default:
			goto done
		}
	}
done:
	word := s
	if i := strings.IndexAny(word, " \t\r\n("); i >= 0 {
		word = word[:i]
	}
	switch strings.ToUpper(word) {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "WITH", "VALUES", "TABLE", "CALL":
		return true
	}
	return false
}

// mysqlValueToString normalises scanned SQL values to string-or-nil as the
// contract requires.
func mysqlValueToString(v any) any {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	case int:
		return strconv.Itoa(x)
	case int8:
		return strconv.FormatInt(int64(x), 10)
	case int16:
		return strconv.FormatInt(int64(x), 10)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.FormatUint(uint64(x), 10)
	case uint16:
		return strconv.FormatUint(uint64(x), 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprintf("%v", x)
	}
}

func mysqlQuery(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	sqlText, ok := paramString(params, "sql")
	if !ok || strings.TrimSpace(sqlText) == "" {
		return nil, errors.New("缺少 sql 参数")
	}
	dbName := strings.TrimSpace(paramStringDefault(params, "database", conn.Database))

	var data map[string]any
	err := withMySQL(ctx, conn, dbName, func(db *sql.DB) error {
		start := time.Now()
		if isQueryStatement(sqlText) {
			rows, err := db.QueryContext(ctx, sqlText)
			if err != nil {
				return fmt.Errorf("MySQL 查询失败: %w", err)
			}
			defer rows.Close()
			cols, err := rows.Columns()
			if err != nil {
				return fmt.Errorf("MySQL 读取列名失败: %w", err)
			}
			if cols == nil {
				cols = []string{}
			}
			resultRows := make([][]any, 0)
			for rows.Next() && len(resultRows) < mysqlMaxRows {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					return fmt.Errorf("MySQL 读取结果行失败: %w", err)
				}
				out := make([]any, len(cols))
				for i, v := range vals {
					out[i] = mysqlValueToString(v)
				}
				resultRows = append(resultRows, out)
			}
			if err := rows.Err(); err != nil {
				return fmt.Errorf("MySQL 读取结果失败: %w", err)
			}
			data = map[string]any{
				"columns":    cols,
				"rows":       resultRows,
				"rowCount":   len(resultRows),
				"affected":   int64(0),
				"durationMs": time.Since(start).Milliseconds(),
			}
			return nil
		}

		res, err := db.ExecContext(ctx, sqlText)
		if err != nil {
			return fmt.Errorf("MySQL 执行失败: %w", err)
		}
		affected, _ := res.RowsAffected()
		data = map[string]any{
			"columns":    []string{},
			"rows":       [][]any{},
			"rowCount":   0,
			"affected":   affected,
			"durationMs": time.Since(start).Milliseconds(),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}
