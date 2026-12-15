package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"logos/internal/model"
)

// eventHub fans events out to SSE clients. Each subscriber has a buffered
// channel; slow clients silently drop events.
type eventHub struct {
	mu      sync.Mutex
	clients map[chan model.Event]struct{}
}

func newEventHub() *eventHub {
	return &eventHub{clients: map[chan model.Event]struct{}{}}
}

func (h *eventHub) subscribe() chan model.Event {
	ch := make(chan model.Event, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *eventHub) unsubscribe(ch chan model.Event) {
	h.mu.Lock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *eventHub) broadcast(evt model.Event) {
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- evt:
		default:
		}
	}
	h.mu.Unlock()
}

func (h *eventHub) closeAll() {
	h.mu.Lock()
	for ch := range h.clients {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *eventHub) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch := h.subscribe()
	defer h.unsubscribe(ch)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	if r.Method == http.MethodHead {
		return
	}

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

type invokeRequest struct {
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args"`
}

func writeInvokeOK(w http.ResponseWriter, result any) {
	body, err := json.Marshal(struct {
		OK     bool `json:"ok"`
		Result any  `json:"result"`
	}{OK: true, Result: result})
	if err != nil {
		writeInvokeError(w, fmt.Errorf("encode result: %w", err))
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func writeInvokeError(w http.ResponseWriter, err error) {
	msg := "rpc failed"
	if err != nil {
		msg = err.Error()
	}
	body, _ := json.Marshal(struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}{OK: false, Error: msg})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// invokeCore dispatches a method call on *Core via reflection, unmarshaling
// each JSON argument into the method's parameter type.
func invokeCore(core *Core, method string, args []json.RawMessage) (result any, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			result = nil
			err = fmt.Errorf("panic in %s: %v", method, rec)
		}
	}()

	method = strings.TrimSpace(method)
	if method == "" {
		return nil, errors.New("missing method")
	}
	mv := reflect.ValueOf(core).MethodByName(method)
	if !mv.IsValid() {
		return nil, fmt.Errorf("method not found: %s", method)
	}
	mt := mv.Type()
	if mt.IsVariadic() {
		return nil, fmt.Errorf("variadic method not supported: %s", method)
	}
	if len(args) < mt.NumIn() {
		return nil, fmt.Errorf("method %s expects %d arguments, got %d", method, mt.NumIn(), len(args))
	}
	if len(args) > mt.NumIn() {
		return nil, fmt.Errorf("method %s expects %d arguments, got %d", method, mt.NumIn(), len(args))
	}

	in := make([]reflect.Value, mt.NumIn())
	for i := 0; i < mt.NumIn(); i++ {
		ptr := reflect.New(mt.In(i))
		raw := bytes.TrimSpace(args[i])
		if len(raw) == 0 {
			raw = []byte("null")
		}
		if jerr := json.Unmarshal(raw, ptr.Interface()); jerr != nil {
			return nil, fmt.Errorf("argument %d for %s: %v", i+1, method, jerr)
		}
		in[i] = ptr.Elem()
	}

	out := mv.Call(in)
	if len(out) == 0 {
		return nil, nil
	}
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	last := out[len(out)-1]
	if len(out) == 1 {
		if out[0].Type().Implements(errorType) {
			if out[0].IsNil() {
				return nil, nil
			}
			return nil, out[0].Interface().(error)
		}
		return out[0].Interface(), nil
	}
	if last.Type().Implements(errorType) {
		if !last.IsNil() {
			return nil, last.Interface().(error)
		}
		return out[0].Interface(), nil
	}
	return out[0].Interface(), nil
}

func (c *Core) handleInvoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeInvokeError(w, errors.New("method not allowed"))
		return
	}
	// The headless API is unauthenticated on loopback to keep the local UI
	// simple, so block browser cross-site calls: require a JSON content type
	// (non-simple request -> CORS preflight, which this server never grants)
	// and reject a mismatched Origin. Non-browser automation (curl, tests)
	// sends no Origin and keeps working.
	if ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))); !strings.HasPrefix(ct, "application/json") {
		writeInvokeError(w, errors.New("content-type must be application/json"))
		return
	}
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			writeInvokeError(w, errors.New("origin not allowed"))
			return
		}
	}
	var req invokeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeInvokeError(w, fmt.Errorf("invalid request body: %v", err))
		return
	}
	result, err := invokeCore(c, req.Method, req.Args)
	if err != nil {
		writeInvokeError(w, err)
		return
	}
	writeInvokeOK(w, result)
}

// ServeHeadless runs the headless HTTP server: static frontend, /api/invoke,
// /api/events (SSE) and /raw, all on one address. It blocks until ctx is
// cancelled, then gracefully shuts the server down and closes the core.
func ServeHeadless(ctx context.Context, addr string, assets fs.FS, core *Core) error {
	if core == nil {
		return errors.New("headless: nil core")
	}
	if assets == nil {
		return errors.New("headless: nil assets")
	}
	if err := core.Start(); err != nil {
		return err
	}

	hub := newEventHub()
	core.SetEmitter(hub.broadcast)
	defer core.Shutdown()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/invoke", core.handleInvoke)
	mux.HandleFunc("/api/events", hub.handleEvents)
	raw := core.RawHandler()
	mux.Handle("/raw", raw)
	mux.Handle("/raw/", raw)
	mux.HandleFunc("/", staticHandler(assets))

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("headless listen %s: %w", addr, err)
	}
	// In headless mode /raw is mounted on this same server, so advertise the
	// real bound address even when addr used :0 or another port.
	core.rawMu.Lock()
	core.headlessRawAddr = ln.Addr().String()
	core.rawMu.Unlock()
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		hub.closeAll()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		serr := srv.Shutdown(shutCtx)
		cancel()
		if serr != nil {
			_ = srv.Close()
		}
		serr = <-errCh
		if serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			return serr
		}
		return nil
	case serr := <-errCh:
		if serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			return serr
		}
		return nil
	}
}

func staticHandler(assets fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Path
		if p == "" || p == "/" {
			p = "/index.html"
		}
		name := strings.TrimPrefix(path.Clean(p), "/")
		if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "../") || !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		data, err := fs.ReadFile(assets, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentTypeFor(name))
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(data)
	}
}

func contentTypeFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	case ".wasm":
		return "application/wasm"
	default:
		return "application/octet-stream"
	}
}
