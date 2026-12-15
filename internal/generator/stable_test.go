package generator

import (
	"strings"
	"testing"
)

func TestStableAgentTemplate(t *testing.T) {
	code, sha, size := StableAgent()
	if size != len(code) || len(sha) != 64 {
		t.Fatalf("unexpected meta: size=%d len=%d sha=%q", size, len(code), sha)
	}
	for _, want := range []string{"--reverse", "--bind", "stream_socket_client", "stream_socket_server", "proc_open", "set_time_limit", "LGSFILE", "LGSFRSP", "lgs_file_handle"} {
		if !strings.Contains(code, want) {
			t.Errorf("agent missing %q", want)
		}
	}
}
