package services

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParamHelpers(t *testing.T) {
	params := map[string]any{
		"str":     "hello",
		"bytes":   []byte("raw"),
		"float":   float64(42),
		"frac":    float64(3.9),
		"num":     json.Number("123"),
		"boolT":   true,
		"boolS":   "true",
		"boolOff": "off",
		"intList": []any{"A", float64(1), true},
		"strList": []string{"X", "Y"},
		"nilVal":  nil,
	}
	if s, ok := paramString(params, "str"); !ok || s != "hello" {
		t.Fatalf("str = %q, %v", s, ok)
	}
	if s, _ := paramString(params, "bytes"); s != "raw" {
		t.Fatalf("bytes = %q", s)
	}
	if s, _ := paramString(params, "float"); s != "42" {
		t.Fatalf("float = %q", s)
	}
	if s, _ := paramString(params, "STR"); s != "hello" {
		t.Fatalf("case-insensitive lookup = %q", s)
	}
	if _, ok := paramString(params, "missing"); ok {
		t.Fatal("missing should not be present")
	}
	if _, ok := paramString(params, "nilVal"); ok {
		t.Fatal("nil value should be treated as absent")
	}
	if got := paramStringDefault(params, "missing", "def"); got != "def" {
		t.Fatalf("default = %q", got)
	}
	if got := paramStringDefault(params, "str", "def"); got != "hello" {
		t.Fatalf("default existing = %q", got)
	}

	if got := paramInt(params, "float", 7); got != 42 {
		t.Fatalf("paramInt(float) = %d", got)
	}
	if got := paramInt(params, "frac", 7); got != 3 {
		t.Fatalf("paramInt(frac) = %d", got)
	}
	if got := paramInt(params, "num", 7); got != 123 {
		t.Fatalf("paramInt(num) = %d", got)
	}
	if got := paramInt(map[string]any{"n": "2048"}, "n", 7); got != 2048 {
		t.Fatalf("paramInt(string) = %d", got)
	}
	if got := paramInt(map[string]any{"n": json.Number("9.5")}, "n", 7); got != 9 {
		t.Fatalf("paramInt(json float) = %d", got)
	}
	if got := paramInt(params, "missing", 7); got != 7 {
		t.Fatalf("paramInt(default) = %d", got)
	}
	if got := paramInt(map[string]any{"n": "not-a-number"}, "n", 7); got != 7 {
		t.Fatalf("paramInt(invalid string) = %d", got)
	}

	if !paramBool(params, "boolT", false) {
		t.Fatal("boolT")
	}
	if !paramBool(params, "boolS", false) {
		t.Fatal("boolS")
	}
	if paramBool(params, "boolOff", true) {
		t.Fatal("boolOff")
	}
	if !paramBool(params, "missing", true) {
		t.Fatal("bool default true")
	}
	if paramBool(map[string]any{"b": float64(0)}, "b", true) {
		t.Fatal("bool zero float")
	}
	if !paramBool(map[string]any{"b": float64(1)}, "b", false) {
		t.Fatal("bool one float")
	}
}

func TestParamStrings(t *testing.T) {
	got, ok, err := paramStrings(map[string]any{"args": []any{"GET", float64(1), true}}, "args")
	if err != nil || !ok || !reflect.DeepEqual(got, []string{"GET", "1", "true"}) {
		t.Fatalf("paramStrings([]any) = %v, %v, %v", got, ok, err)
	}
	got, ok, err = paramStrings(map[string]any{"args": []string{"A", "B"}}, "args")
	if err != nil || !ok || !reflect.DeepEqual(got, []string{"A", "B"}) {
		t.Fatalf("paramStrings([]string) = %v, %v, %v", got, ok, err)
	}
	if _, _, err := paramStrings(map[string]any{"args": float64(3)}, "args"); err == nil {
		t.Fatal("expected error for non-array args")
	}
	if _, ok, err := paramStrings(map[string]any{}, "args"); ok || err != nil {
		t.Fatalf("paramStrings(missing) = %v, %v", ok, err)
	}
}

func TestSplitArgs(t *testing.T) {
	cases := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{in: "GET foo", want: []string{"GET", "foo"}},
		{in: `  SET  "hello world"  'a b'  `, want: []string{"SET", "hello world", "a b"}},
		{in: `A "x\"y" b\ c`, want: []string{"A", `x"y`, "b c"}},
		{in: `"" empty`, want: []string{"", "empty"}},
		{in: `ECHO "line1\nline2"`, want: []string{"ECHO", "line1\nline2"}},
		{in: "   ", want: nil},
		{in: `GET "unterminated`, wantErr: true},
	}
	for _, tc := range cases {
		got, err := splitArgs(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("splitArgs(%q) expected error, got %v", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("splitArgs(%q) unexpected error: %v", tc.in, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("splitArgs(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}

func TestIsTextBytesAndEncode(t *testing.T) {
	if !isTextBytes([]byte("hello 世界")) {
		t.Fatal("utf8 text should be text")
	}
	if isTextBytes([]byte{0x00, 0x01, 0x02}) {
		t.Fatal("NUL bytes should be binary")
	}
	if isTextBytes([]byte{0xff, 0xfe}) {
		t.Fatal("invalid utf8 should be binary")
	}
	content, b64 := encodeContent([]byte("plain"))
	if b64 || content != "plain" {
		t.Fatalf("encodeContent(text) = %q, %v", content, b64)
	}
	content, b64 = encodeContent([]byte{0x00, 0xff})
	if !b64 || content != "AP8=" {
		t.Fatalf("encodeContent(binary) = %q, %v", content, b64)
	}
	if got := truncateString("abcdef", 3); got != "abc" {
		t.Fatalf("truncateString = %q", got)
	}
	if got := truncateString("abc", 10); got != "abc" {
		t.Fatalf("truncateString short = %q", got)
	}
	if got := sha256Hex([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("sha256Hex = %q", got)
	}
}

func TestNormalizeType(t *testing.T) {
	cases := map[string]string{
		"Redis":    "redis",
		" es ":     "elasticsearch",
		"elastic":  "elasticsearch",
		"mongo":    "mongodb",
		"memcache": "memcached",
		"":         "generic",
		"postgres": "postgres",
	}
	for in, want := range cases {
		if got := normalizeType(in); got != want {
			t.Fatalf("normalizeType(%q) = %q, want %q", in, got, want)
		}
	}
}
