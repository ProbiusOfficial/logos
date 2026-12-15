package services

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"logos/internal/model"
)

// esClient builds an HTTP client whose transport dials through the optional
// SOCKS5 proxy (never via environment proxies) and returns the base URL.
// Callers should defer closing idle connections via the returned cleanup.
func esClient(ctx context.Context, conn model.ServiceConn) (*http.Client, string, func(), error) {
	addr, err := serviceAddr(conn, "elasticsearch")
	if err != nil {
		return nil, "", nil, err
	}
	d, err := newDialer(conn, callTimeout)
	if err != nil {
		return nil, "", nil, err
	}
	scheme := "http"
	if conn.Extra != nil {
		if s := strings.ToLower(strings.TrimSpace(conn.Extra["scheme"])); s == "http" || s == "https" {
			scheme = s
		}
	}
	tr := &http.Transport{
		Proxy:               nil, // never use environment HTTP_PROXY
		DialContext:         d.DialContext,
		MaxIdleConns:        2,
		IdleConnTimeout:     10 * time.Second,
		TLSHandshakeTimeout: remainingTimeout(ctx, 10*time.Second),
		TLSClientConfig: &tls.Config{
			// 授权测试工具：内网 ES 常使用自签名证书；https 模式下跳过证书校验。
			InsecureSkipVerify: true, //nolint:gosec
		},
	}
	client := &http.Client{Transport: tr}
	return client, scheme + "://" + addr, func() { tr.CloseIdleConnections() }, nil
}

func esGET(ctx context.Context, conn model.ServiceConn, apiPath string) ([]byte, error) {
	client, base, cleanup, err := esClient(ctx, conn)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+apiPath, nil)
	if err != nil {
		return nil, fmt.Errorf("构建 Elasticsearch 请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if conn.Username != "" || conn.Password != "" {
		req.SetBasicAuth(conn.Username, conn.Password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Elasticsearch 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("Elasticsearch 读取响应失败: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		if snippet == "" {
			return nil, fmt.Errorf("Elasticsearch 返回 HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("Elasticsearch 返回 HTTP %d: %s", resp.StatusCode, snippet)
	}
	return body, nil
}

func elasticsearchHealth(ctx context.Context, conn model.ServiceConn) (map[string]any, error) {
	body, err := esGET(ctx, conn, "/_cluster/health")
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("解析 Elasticsearch 健康检查响应失败: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

func elasticsearchIndices(ctx context.Context, conn model.ServiceConn) ([]string, error) {
	body, err := esGET(ctx, conn, "/_cat/indices?format=json")
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("解析 Elasticsearch 索引列表失败: %w", err)
	}
	indices := make([]string, 0, len(rows))
	for _, row := range rows {
		if v, ok := row["index"].(string); ok && v != "" {
			indices = append(indices, v)
			continue
		}
		if v, ok := row["i"].(string); ok && v != "" {
			indices = append(indices, v)
		}
	}
	return indices, nil
}

func elasticsearchCall(ctx context.Context, conn model.ServiceConn, op string, params map[string]any) (map[string]any, error) {
	_ = params
	switch op {
	case "health":
		return elasticsearchHealth(ctx, conn)
	case "indices":
		indices, err := elasticsearchIndices(ctx, conn)
		if err != nil {
			return nil, err
		}
		return map[string]any{"indices": indices}, nil
	default:
		return nil, fmt.Errorf("elasticsearch 不支持的操作: %s", op)
	}
}

func testElasticsearch(ctx context.Context, conn model.ServiceConn) (string, error) {
	health, err := elasticsearchHealth(ctx, conn)
	if err != nil {
		return "", err
	}
	status := ""
	if s, ok := health["status"].(string); ok {
		status = s
	}
	if status != "" {
		return "elasticsearch " + status, nil
	}
	return "elasticsearch ok", nil
}
