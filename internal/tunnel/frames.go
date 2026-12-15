package tunnel

import "bytes"

const (
	stableFramePrefix   = "\x00LGSFRSP:"
	stableFrameMaxBytes = 32 << 20
)

// stableOutputFilter separates in-band file response frames
// ("\x00LGSFRSP:<id>:<base64(json)>\n") from terminal output. Frames may be
// split across arbitrary read chunks, so partial prefixes/lines are buffered
// until enough bytes arrive.
type StableOutputFilter struct {
	connID   string
	buf      []byte
	dispatch func(connID, id string, payload []byte)
}

func NewStableOutputFilter(connID string, dispatch func(connID, id string, payload []byte)) *StableOutputFilter {
	return &StableOutputFilter{connID: connID, dispatch: dispatch}
}

// Feed consumes one output chunk and returns the bytes that should be shown
// in the terminal (frames removed).
func (f *StableOutputFilter) Feed(chunk []byte) []byte {
	if len(chunk) == 0 {
		return nil
	}
	f.buf = append(f.buf, chunk...)
	var out []byte
	magic := []byte(stableFramePrefix)
	for len(f.buf) > 0 {
		idx := bytes.IndexByte(f.buf, 0)
		if idx < 0 {
			out = append(out, f.buf...)
			f.buf = f.buf[:0]
			break
		}
		if idx > 0 {
			out = append(out, f.buf[:idx]...)
			f.buf = f.buf[idx:]
		}
		// f.buf now starts with NUL.
		rem := f.buf
		if len(rem) < len(magic) {
			if bytes.HasPrefix(magic, rem) {
				break // wait for the rest of the magic prefix
			}
			out = append(out, 0)
			f.buf = rem[1:]
			continue
		}
		if !bytes.HasPrefix(rem, magic) {
			out = append(out, 0)
			f.buf = rem[1:]
			continue
		}
		nl := bytes.IndexByte(rem, '\n')
		if nl < 0 {
			if len(rem) > stableFrameMaxBytes {
				// Give up on an unterminated oversized frame rather than
				// buffering unbounded output.
				out = append(out, rem...)
				f.buf = f.buf[:0]
			}
			break
		}
		line := rem[len(magic):nl]
		f.buf = rem[nl+1:]
		if sep := bytes.IndexByte(line, ':'); sep > 0 && f.dispatch != nil {
			id := string(line[:sep])
			payload := append([]byte(nil), line[sep+1:]...)
			f.dispatch(f.connID, id, payload)
		}
	}
	return out
}
