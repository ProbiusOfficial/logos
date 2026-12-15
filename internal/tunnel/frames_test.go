package tunnel

import (
	"testing"
)

func TestStableOutputFilterStripsFramesAcrossChunks(t *testing.T) {
	type frame struct {
		connID, id string
		payload    []byte
	}
	var got []frame
	f := NewStableOutputFilter("c1", func(connID, id string, payload []byte) {
		got = append(got, frame{connID, id, append([]byte(nil), payload...)})
	})
	stream := []byte("before\x00LGSFRSP:sf1:QUJD\nmiddle\x00LGSFRSP:sf2:REVG\n\x00not-a-frameafter")
	var out []byte
	// Feed one byte at a time to force partial prefix / partial line buffering.
	for i := range stream {
		out = append(out, f.Feed(stream[i:i+1])...)
	}
	if string(out) != "beforemiddle\x00not-a-frameafter" {
		t.Fatalf("terminal stream = %q", out)
	}
	if len(got) != 2 || got[0].connID != "c1" || got[0].id != "sf1" || string(got[0].payload) != "QUJD" ||
		got[1].id != "sf2" || string(got[1].payload) != "REVG" {
		t.Fatalf("frames = %+v", got)
	}
	// The same stream in a single chunk must behave identically.
	f2 := NewStableOutputFilter("c2", nil)
	if out2 := f2.Feed(stream); string(out2) != string(out) {
		t.Fatalf("single chunk output = %q", out2)
	}
}

func TestStableOutputFilterPlainAndNULTerminalBytes(t *testing.T) {
	f := NewStableOutputFilter("c1", nil)
	if got := string(f.Feed([]byte("plain output\r\n"))); got != "plain output\r\n" {
		t.Fatalf("plain = %q", got)
	}
	if got := string(f.Feed([]byte{0x00, 'x'})); got != string([]byte{0x00, 'x'}) {
		t.Fatalf("nul = %v", []byte(got))
	}
}
