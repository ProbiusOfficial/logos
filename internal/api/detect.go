package api

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"logos/internal/model"
	"logos/internal/payload"
)

const detectTimeout = 8 * time.Second

// DetectSession probes a WebShell URL using the supplied parameter name (or
// the first query key of the URL) and reports which protocol answered.
func (c *Core) DetectSession(req model.DetectRequest) (model.DetectResult, error) {
	rawURL := strings.TrimSpace(req.URL)
	if rawURL == "" {
		return model.DetectResult{}, errors.New("URL 为空")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return model.DetectResult{}, fmt.Errorf("URL %q 无效（需要 http:// 或 https:// 地址）", req.URL)
	}

	param := strings.TrimSpace(req.Param)
	if param == "" {
		for k := range u.Query() {
			param = k
			break
		}
	}
	if param == "" {
		param = "cmd"
	}
	if !validParamName(param) {
		return model.DetectResult{}, fmt.Errorf("参数名称 %q 无效（仅支持字母、数字、下划线，且不以数字开头）", req.Param)
	}

	result := model.DetectResult{Param: param, Attempts: []model.DetectAttempt{}}
	nonce := fmt.Sprintf("LGS_%d", time.Now().UnixNano())

	// Manual protocol override from the advanced options.
	if a := strings.TrimSpace(req.Adapter); a != "" && !strings.EqualFold(a, "auto") {
		return detectManual(result, a, param, req.Password, req.Proxy, rawURL, nonce)
	}

	// 1) Generic command shells: GET first, then POST.
	methodFilter := strings.ToUpper(strings.TrimSpace(req.Method))
	if methodFilter != "GET" && methodFilter != "POST" {
		methodFilter = ""
	}
	for _, method := range []string{"GET", "POST"} {
		if methodFilter != "" && methodFilter != method {
			continue
		}
		adapter := "cmd_get"
		if method == "POST" {
			adapter = "cmd_post"
		}
		att := probeCmd(rawURL, adapter, method, param, req.Password, req.Proxy, nonce)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			return detectSuccess(result, adapter, method, param, att.LatencyMs), nil
		}
	}

	// 2) Logos one-line eval shells (mini_raw / mini_base64 / mini_obf).
	for _, id := range []string{"mini_raw", "mini_base64", "mini_obf"} {
		att, msg := probeEval(rawURL, id, param, req.Password, req.Proxy)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			res := detectSuccess(result, id, "POST", param, att.LatencyMs)
			if msg != "" {
				res.Message = msg
			}
			return res, nil
		}
	}

	// 3) Logos AES shell, only when a password was supplied.
	if strings.TrimSpace(req.Password) != "" {
		att, msg := probeLogos(rawURL, param, req.Password, req.Proxy)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			res := detectSuccess(result, "logos", "POST", param, att.LatencyMs)
			if msg != "" {
				res.Message = msg
			}
			return res, nil
		}
	}

	result.OK = false
	result.Message = "未识别到可用协议"
	return result, nil
}

// detectManual validates exactly the protocol selected in advanced options.
func detectManual(result model.DetectResult, adapter, param, password, proxy, rawURL, nonce string) (model.DetectResult, error) {
	switch adapter {
	case "cmd_get", "cmd_post":
		method := "GET"
		if adapter == "cmd_post" {
			method = "POST"
		}
		att := probeCmd(rawURL, adapter, method, param, password, proxy, nonce)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			return detectSuccess(result, adapter, method, param, att.LatencyMs), nil
		}
	case "mini_raw", "mini_base64", "mini_obf":
		att, msg := probeEval(rawURL, adapter, param, password, proxy)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			res := detectSuccess(result, adapter, "POST", param, att.LatencyMs)
			if msg != "" {
				res.Message = msg
			}
			return res, nil
		}
	case "logos":
		if strings.TrimSpace(password) == "" {
			return model.DetectResult{}, errors.New("logos 协议需要设置密码")
		}
		att, msg := probeLogos(rawURL, param, password, proxy)
		result.Attempts = append(result.Attempts, att)
		if att.OK {
			res := detectSuccess(result, "logos", "POST", param, att.LatencyMs)
			if msg != "" {
				res.Message = msg
			}
			return res, nil
		}
	default:
		return model.DetectResult{}, fmt.Errorf("不支持的协议 %q", adapter)
	}
	result.OK = false
	result.Message = "未识别到可用协议"
	return result, nil
}

func detectSuccess(result model.DetectResult, adapter, method, param string, latency int64) model.DetectResult {
	result.OK = true
	result.Adapter = adapter
	result.Method = method
	result.Param = param
	result.LatencyMs = latency
	result.Capabilities = []string{"exec"}
	if adapter == "mini_raw" || adapter == "mini_base64" || adapter == "mini_obf" || adapter == "logos" {
		result.Capabilities = []string{"exec", "file"}
	}
	result.Message = method + " " + param + " ok"
	return result
}

func newProbeClient(rawURL, adapter, param, password, proxy string) (*payload.Client, error) {
	sess := model.Session{
		Kind: "webshell", Lang: "php", Payload: adapter, URL: rawURL,
		Param: param, Password: password, Proxy: proxy, Encode: "raw",
	}
	return payload.NewClient(sess, payload.Options{Timeout: detectTimeout})
}

func probeCmd(rawURL, adapter, method, param, password, proxy, nonce string) (att model.DetectAttempt) {
	att = model.DetectAttempt{Stage: "cmd", Method: method, Param: param, Adapter: adapter}
	start := time.Now()
	defer func() { att.LatencyMs = time.Since(start).Milliseconds() }()

	cl, err := newProbeClient(rawURL, adapter, param, password, proxy)
	if err != nil {
		att.Detail = err.Error()
		return att
	}
	ctx, cancel := context.WithTimeout(context.Background(), detectTimeout)
	defer cancel()
	res, err := cl.Exec(ctx, "echo "+nonce)
	if err != nil {
		att.Detail = truncateRunes(err.Error(), 160)
		return att
	}
	if strings.Contains(res.Stdout, nonce) {
		att.OK = true
		att.Detail = "nonce 回显"
		return att
	}
	att.Detail = "响应未包含探针 nonce"
	return att
}

func probeEval(rawURL, adapter, param, password, proxy string) (att model.DetectAttempt, msg string) {
	att = model.DetectAttempt{Stage: "eval", Method: "POST", Param: param, Adapter: adapter}
	start := time.Now()
	defer func() { att.LatencyMs = time.Since(start).Milliseconds() }()

	cl, err := newProbeClient(rawURL, adapter, param, password, proxy)
	if err != nil {
		att.Detail = err.Error()
		return att, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), detectTimeout)
	defer cancel()
	tr, err := cl.Test(ctx)
	if err != nil {
		att.Detail = truncateRunes(err.Error(), 160)
		return att, ""
	}
	if !tr.OK {
		att.Detail = truncateRunes(tr.Message, 160)
		return att, ""
	}
	att.OK = true
	att.Detail = tr.Message
	return att, tr.Message
}

func probeLogos(rawURL, param, password, proxy string) (att model.DetectAttempt, msg string) {
	att = model.DetectAttempt{Stage: "aes", Method: "POST", Param: param, Adapter: "logos"}
	start := time.Now()
	defer func() { att.LatencyMs = time.Since(start).Milliseconds() }()

	cl, err := newProbeClient(rawURL, "logos", param, password, proxy)
	if err != nil {
		att.Detail = err.Error()
		return att, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), detectTimeout)
	defer cancel()
	tr, err := cl.Test(ctx)
	if err != nil {
		att.Detail = truncateRunes(err.Error(), 160)
		return att, ""
	}
	if !tr.OK {
		att.Detail = truncateRunes(tr.Message, 160)
		return att, ""
	}
	att.OK = true
	att.Detail = tr.Message
	return att, tr.Message
}

func validParamName(p string) bool {
	if p == "" || len(p) > 33 {
		return false
	}
	for i, r := range p {
		if r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}
