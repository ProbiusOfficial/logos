package generator

import (
	"strings"
	"testing"
)

func TestHTTPAgentTemplate(t *testing.T) {
	token := "0123456789abcdef0123456789abcdef"
	code, sha, size := HTTPAgent(token)
	if size != len(code) || len(sha) != 64 {
		t.Fatalf("unexpected meta: size=%d len=%d sha=%q", size, len(code), sha)
	}
	if strings.Contains(code, "__LGS_TOKEN__") {
		t.Fatal("token placeholder was not replaced")
	}
	if !strings.Contains(code, "'"+token+"'") {
		t.Fatal("generated agent does not embed the token")
	}
	for _, want := range []string{"--worker", "HTTP_X_LGS_TOKEN", "X-Lgs-Offset", "op === 'io'", "op === 'ping'", "op === 'resize'", "proc_open", "lgs_http_state_dir", "LGSFILE", "LGSFRSP", "lgs_file_handle"} {
		if !strings.Contains(code, want) {
			t.Errorf("HTTP agent missing %q", want)
		}
	}
	// Different tokens must yield different code and hashes.
	code2, sha2, _ := HTTPAgent("fedcba9876543210fedcba9876543210")
	if code == code2 || sha == sha2 {
		t.Fatal("different tokens produced identical agent")
	}
}
