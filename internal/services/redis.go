package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"logos/internal/model"
)

const (
	redisKeysLimit = 500
	redisValueMax  = 256 * 1024 // 256KB
)

// redisKeyInfo is one row of the redis `keys` reply. JSON field names match
// the contract: key, type, ttl, size.
type redisKeyInfo struct {
	Key  string `json:"key"`
	Type string `json:"type"`
	TTL  int64  `json:"ttl"`
	Size int64  `json:"size"`
}

func redisOptions(ctx context.Context, conn model.ServiceConn, typ string) (*redis.Options, error) {
	addr, err := serviceAddr(conn, typ)
	if err != nil {
		return nil, err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return nil, err
	}
	timeout := remainingTimeout(ctx, 20*time.Second)
	opt := &redis.Options{
		Addr:             addr,
		Dialer:           d.DialContext,
		Username:         conn.Username,
		Password:         conn.Password,
		DialTimeout:      remainingTimeout(ctx, 8*time.Second),
		ReadTimeout:      timeout,
		WriteTimeout:     timeout,
		PoolSize:         1,
		MinIdleConns:     0,
		MaxRetries:       -1, // -1 disables retries; fail fast
		DisableIndentity: true,
	}
	if dbStr := strings.TrimSpace(conn.Database); dbStr != "" {
		if n, convErr := strconv.Atoi(dbStr); convErr == nil && n >= 0 {
			opt.DB = n
		}
	}
	return opt, nil
}

func newRedisClient(ctx context.Context, conn model.ServiceConn) (*redis.Client, error) {
	opt, err := redisOptions(ctx, conn, "redis")
	if err != nil {
		return nil, err
	}
	return redis.NewClient(opt), nil
}

// redisTTL converts go-redis' TTL result (seconds as time.Duration, with -1
// no-expire and -2 missing represented as raw -1/-2) into seconds.
func redisTTL(d time.Duration) int64 {
	if d == -1 || d == -2 {
		return int64(d)
	}
	return int64(d / time.Second)
}

func redisCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	switch op {
	case "keys":
		return redisKeys(ctx, conn, params)
	case "get":
		return redisGet(ctx, conn, params)
	case "cmd":
		return redisCmd(ctx, conn, params)
	case "ping":
		return redisPing(ctx, conn)
	default:
		return nil, fmt.Errorf("redis 不支持的操作: %s", op)
	}
}

func redisPing(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	client, err := newRedisClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	pong, err := client.Ping(ctx).Result()
	if err != nil {
		return nil, fmt.Errorf("redis ping 失败: %w", err)
	}
	if pong == "" {
		pong = "PONG"
	}
	return map[string]any{"message": pong}, nil
}

func testRedis(ctx context.Context, conn model.ServiceConn) (string, error) {
	client, err := newRedisClient(ctx, conn)
	if err != nil {
		return "", err
	}
	defer client.Close()
	if err := client.Ping(ctx).Err(); err != nil {
		return "", fmt.Errorf("redis 连接或认证失败: %w", err)
	}
	version := ""
	if info, err := client.Info(ctx, "server").Result(); err == nil {
		for _, line := range strings.Split(info, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "redis_version:") {
				version = strings.TrimSpace(strings.TrimPrefix(line, "redis_version:"))
				break
			}
		}
	}
	if version != "" {
		return "redis PONG · v" + version, nil
	}
	return "redis PONG", nil
}

func redisKeys(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	pattern := paramStringDefault(params, "pattern", "*")
	client, err := newRedisClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	// SCAN in batches, de-duplicating and stopping at 500 keys.
	seen := make(map[string]struct{})
	keys := make([]string, 0, 64)
	var cursor uint64
	for len(keys) < redisKeysLimit {
		batch, next, err := client.Scan(ctx, cursor, pattern, 200).Result()
		if err != nil {
			return nil, fmt.Errorf("redis keys 扫描失败: %w", err)
		}
		for _, k := range batch {
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
			if len(keys) >= redisKeysLimit {
				break
			}
		}
		cursor = next
		if cursor == 0 {
			break
		}
	}

	entries := make([]redisKeyInfo, 0, len(keys))
	const batchSize = 100
	for start := 0; start < len(keys); start += batchSize {
		end := start + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		batchKeys := keys[start:end]
		typeCmds := make([]*redis.StatusCmd, len(batchKeys))
		ttlCmds := make([]*redis.DurationCmd, len(batchKeys))
		memCmds := make([]*redis.IntCmd, len(batchKeys))
		pipe := client.Pipeline()
		for i, k := range batchKeys {
			typeCmds[i] = pipe.Type(ctx, k)
			ttlCmds[i] = pipe.TTL(ctx, k)
			memCmds[i] = pipe.MemoryUsage(ctx, k)
		}
		// MEMORY USAGE is unavailable on older servers; individual command
		// errors are tolerated, so ignore the aggregate Exec error and inspect
		// each command.
		_, _ = pipe.Exec(ctx)
		for i, k := range batchKeys {
			typ, terr := typeCmds[i].Result()
			if terr != nil {
				return nil, fmt.Errorf("redis 读取键类型失败: %w", terr)
			}
			ttl := int64(-1)
			if d, derr := ttlCmds[i].Result(); derr == nil {
				ttl = redisTTL(d)
			}
			size := int64(0)
			if sz, serr := memCmds[i].Result(); serr == nil {
				size = sz
			}
			entries = append(entries, redisKeyInfo{Key: k, Type: typ, TTL: ttl, Size: size})
		}
	}
	return map[string]any{"keys": entries}, nil
}

func redisGet(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	key, ok := paramString(params, "key")
	if !ok || key == "" {
		return nil, errors.New("缺少 key 参数")
	}
	client, err := newRedisClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	typ, err := client.Type(ctx, key).Result()
	if err != nil {
		return nil, fmt.Errorf("redis 读取键类型失败: %w", err)
	}
	if typ == "none" {
		return nil, fmt.Errorf("键不存在: %s", key)
	}
	ttl := int64(-1)
	if d, derr := client.TTL(ctx, key).Result(); derr == nil {
		ttl = redisTTL(d)
	}

	var value string
	switch typ {
	case "string":
		v, gerr := client.Get(ctx, key).Result()
		if gerr != nil {
			if errors.Is(gerr, redis.Nil) {
				return nil, fmt.Errorf("键不存在: %s", key)
			}
			return nil, fmt.Errorf("redis 读取 string 失败: %w", gerr)
		}
		value = v
	case "hash":
		m, herr := client.HGetAll(ctx, key).Result()
		if herr != nil {
			return nil, fmt.Errorf("redis 读取 hash 失败: %w", herr)
		}
		b, merr := json.Marshal(m)
		if merr != nil {
			return nil, fmt.Errorf("redis 序列化 hash 失败: %w", merr)
		}
		value = string(b)
	case "list":
		items, lerr := client.LRange(ctx, key, 0, -1).Result()
		if lerr != nil {
			return nil, fmt.Errorf("redis 读取 list 失败: %w", lerr)
		}
		value = strings.Join(items, "\n")
	case "set":
		items, serr := client.SMembers(ctx, key).Result()
		if serr != nil {
			return nil, fmt.Errorf("redis 读取 set 失败: %w", serr)
		}
		sort.Strings(items)
		if items == nil {
			items = []string{}
		}
		b, merr := json.Marshal(items)
		if merr != nil {
			return nil, fmt.Errorf("redis 序列化 set 失败: %w", merr)
		}
		value = string(b)
	case "zset":
		zs, zerr := client.ZRangeWithScores(ctx, key, 0, -1).Result()
		if zerr != nil {
			return nil, fmt.Errorf("redis 读取 zset 失败: %w", zerr)
		}
		items := make([]map[string]any, 0, len(zs))
		for _, z := range zs {
			items = append(items, map[string]any{"member": fmt.Sprint(z.Member), "score": z.Score})
		}
		b, merr := json.Marshal(items)
		if merr != nil {
			return nil, fmt.Errorf("redis 序列化 zset 失败: %w", merr)
		}
		value = string(b)
	case "stream":
		msgs, xerr := client.XRange(ctx, key, "-", "+").Result()
		if xerr != nil {
			return nil, fmt.Errorf("redis 读取 stream 失败: %w", xerr)
		}
		items := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			items = append(items, map[string]any{"id": m.ID, "values": m.Values})
		}
		b, merr := json.Marshal(items)
		if merr != nil {
			return nil, fmt.Errorf("redis 序列化 stream 失败: %w", merr)
		}
		value = string(b)
	default:
		// Unknown/module types: return a descriptive placeholder rather than
		// pretending to understand the payload.
		value = "(暂不支持查看类型为 " + typ + " 的键)"
	}

	value = truncateString(value, redisValueMax)
	return map[string]any{
		"key":   key,
		"type":  typ,
		"ttl":   ttl,
		"value": value,
	}, nil
}

func redisCmd(ctx context.Context, conn model.ServiceConn, params map[string]any) (map[string]any, error) {
	var (
		args []string
		err  error
	)
	if raw, ok, aerr := paramStrings(params, "args"); aerr != nil {
		return nil, aerr
	} else if ok && len(raw) > 0 {
		args = raw
	} else if cmdStr, sok := paramString(params, "command"); sok && strings.TrimSpace(cmdStr) != "" {
		args, err = splitArgs(cmdStr)
		if err != nil {
			return nil, fmt.Errorf("解析 command 参数失败: %w", err)
		}
	}
	if len(args) == 0 {
		return nil, errors.New("缺少 command 或 args 参数")
	}

	client, err := newRedisClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	iface := make([]any, len(args))
	for i, a := range args {
		iface[i] = a
	}
	cmd := client.Do(ctx, iface...)
	if cerr := cmd.Err(); cerr != nil {
		if errors.Is(cerr, redis.Nil) {
			return map[string]any{"reply": "(nil)"}, nil
		}
		return nil, fmt.Errorf("redis 命令 %s 执行失败: %w", args[0], cerr)
	}
	return map[string]any{"reply": formatRedisReply(cmd.Val())}, nil
}

// formatRedisReply renders a RESP reply as a human-readable string. Scalars
// are printed bare (like redis-cli); arrays/maps are JSON encoded for clarity.
func formatRedisReply(v any) string {
	switch x := v.(type) {
	case nil:
		return "(nil)"
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case time.Time:
		return x.Format(time.RFC3339)
	default:
		b, err := json.Marshal(x)
		if err == nil {
			return string(b)
		}
		return fmt.Sprint(x)
	}
}
