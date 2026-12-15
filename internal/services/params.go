package services

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// lookupParam finds a parameter key, preferring an exact match and falling
// back to a case-insensitive match. Params may be nil.
func lookupParam(params map[string]any, key string) (any, bool) {
	if params == nil {
		return nil, false
	}
	if v, ok := params[key]; ok {
		return v, true
	}
	for k, v := range params {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return nil, false
}

// scalarToString converts a decoded JSON value (string, float64, json.Number,
// bool, []byte, integer kinds) into a string.
func scalarToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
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
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

// paramString returns a string parameter and whether it was present.
func paramString(params map[string]any, key string) (string, bool) {
	v, ok := lookupParam(params, key)
	if !ok || v == nil {
		return "", false
	}
	return scalarToString(v), true
}

// paramStringDefault returns a string parameter or def when absent/empty.
func paramStringDefault(params map[string]any, key, def string) string {
	if s, ok := paramString(params, key); ok && s != "" {
		return s
	}
	return def
}

// paramInt returns an integer parameter. JSON numbers arrive as float64 or
// json.Number; numeric strings are also accepted.
func paramInt(params map[string]any, key string, def int64) int64 {
	v, ok := lookupParam(params, key)
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case int:
		return int64(x)
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case uint:
		return int64(x)
	case uint8:
		return int64(x)
	case uint16:
		return int64(x)
	case uint32:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case float32:
		return int64(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		if f, err := x.Float64(); err == nil {
			return int64(f)
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return def
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int64(f)
		}
	case bool:
		if x {
			return 1
		}
		return 0
	}
	return def
}

// paramBool returns a boolean parameter; accepts bool, numbers and common
// string spellings ("true", "1", "yes", "on").
func paramBool(params map[string]any, key string, def bool) bool {
	v, ok := lookupParam(params, key)
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "yes", "on":
			return true
		case "false", "0", "no", "off", "":
			return false
		}
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f != 0
		}
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	}
	return def
}

// paramStrings converts a parameter into a string slice. It accepts []string,
// []any, or a single string (split on whitespace if the caller wants that).
func paramStrings(params map[string]any, key string) ([]string, bool, error) {
	v, ok := lookupParam(params, key)
	if !ok || v == nil {
		return nil, false, nil
	}
	switch x := v.(type) {
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out, true, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, scalarToString(item))
		}
		return out, true, nil
	case string:
		return []string{x}, true, nil
	default:
		return nil, true, fmt.Errorf("参数 %s 必须是字符串数组", key)
	}
}

// splitArgs splits a command line into arguments, shell style. It supports
// single quotes (literal), double quotes (with \" \\ \n \t \r escapes) and
// backslash escapes outside quotes.
func splitArgs(s string) ([]string, error) {
	var (
		args    []string
		cur     strings.Builder
		inToken bool
		quote   rune
		escaped bool
	)
	for _, r := range s {
		if escaped {
			switch r {
			case 'n':
				cur.WriteRune('\n')
			case 't':
				cur.WriteRune('\t')
			case 'r':
				cur.WriteRune('\r')
			default:
				cur.WriteRune(r)
			}
			escaped = false
			inToken = true
			continue
		}
		if quote != 0 {
			if r == '\\' && quote == '"' {
				escaped = true
				continue
			}
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			inToken = true
			continue
		}
		switch r {
		case '\\':
			escaped = true
			inToken = true
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\n', '\r':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	if quote != 0 {
		return nil, errors.New("命令引号未闭合")
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args, nil
}

// isTextBytes reports whether data looks like UTF-8 text (valid UTF-8 and no
// NUL bytes). Non-text payloads are transported as base64.
func isTextBytes(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for _, b := range data {
		if b == 0 {
			return false
		}
	}
	return true
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func encodeContent(data []byte) (content string, base64Flag bool) {
	if isTextBytes(data) {
		return string(data), false
	}
	return base64.StdEncoding.EncodeToString(data), true
}

func truncateString(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[:max]
}
