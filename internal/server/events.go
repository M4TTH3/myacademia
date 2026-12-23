package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"myacademia/internal/auth"
	"myacademia/internal/vault"
)

// GET /api/events streams every change made through the vault, and to
// browsers what Claude asks to show. There is no replay, so a client that
// reconnects reloads what it shows.

const (
	maxEventStreams   = 64
	eventHeartbeat    = 25 * time.Second // a ping, and another look at the caller's sign-in
	eventBuffer       = 256              // events a stream may fall behind before it is dropped
	eventWriteTimeout = 30 * time.Second // ends a stream whose client stopped reading
)

// changeEvent is one change as sent to clients.
type changeEvent struct {
	Op     vault.Op `json:"op"`
	Path   string   `json:"path"`
	To     string   `json:"to,omitempty"`
	Folder bool     `json:"folder"`
	Hash   string   `json:"hash,omitempty"`
	Actor  string   `json:"actor"`
}

// eventHub fans events out to the open streams. A stream is a browser's or
// an API key's.
type eventHub struct {
	mu     sync.Mutex
	subs   map[chan []byte]string // the window a browser's is for, "" for a key's
	closed bool
}

func newEventHub() *eventHub {
	return &eventHub{subs: map[chan []byte]string{}}
}

// publish is a vault observer. It runs under the vault lock, so it never
// blocks: a stream whose buffer is full is dropped.
func (h *eventHub) publish(_ context.Context, c vault.Change) {
	data, err := json.Marshal(changeEvent{Op: c.Op, Path: c.Path, To: c.To, Folder: c.Folder, Hash: c.Hash, Actor: c.Actor})
	if err != nil {
		return
	}
	h.send(fmt.Appendf(nil, "event: change\ndata: %s\n\n", data), false)
}

// toBrowsers sends msg to the browsers only, and returns how many there are.
func (h *eventHub) toBrowsers(msg []byte) int { return h.send(msg, true) }

// windows are the browser windows that have the app open.
func (h *eventHub) windows() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	open := map[string]bool{}
	for _, window := range h.subs {
		if window != "" {
			open[window] = true
		}
	}
	return open
}

func (h *eventHub) send(msg []byte, browsers bool) (n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch, window := range h.subs {
		if browsers && window == "" {
			continue
		}
		select {
		case ch <- msg:
			n++
		default:
			delete(h.subs, ch)
			close(ch)
		}
	}
	return n
}

// subscribe returns a channel of encoded events, or false when the hub is
// closed or full. The channel is closed when the stream is dropped.
func (h *eventHub) subscribe(window string) (chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.subs) >= maxEventStreams {
		return nil, false
	}
	ch := make(chan []byte, eventBuffer)
	h.subs[ch] = window
	return ch, true
}

func (h *eventHub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[ch]; ok {
		delete(h.subs, ch)
		close(ch)
	}
}

// close ends every stream and refuses new ones, so shutdown need not wait for them.
func (h *eventHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.subs {
		close(ch)
	}
	clear(h.subs)
}

// events streams events until the client leaves, signs out or has
// its key revoked, falls too far behind, or the server shuts down.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	browser := p.Via == auth.ViaSession
	window := ""
	if browser {
		window = cmp.Or(r.URL.Query().Get("window"), "?")
	}
	ch, ok := s.hub.subscribe(window)
	if !ok {
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusServiceUnavailable, "too many open event streams")
		return
	}
	defer s.hub.unsubscribe(ch)

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
	// retry sets how long a browser waits before reconnecting.
	if !writeEvent(w, rc, []byte("retry: 3000\n: connected\n\n")) {
		return
	}
	if browser {
		// What Claude asked to show while no window was there to open it.
		if msg := s.shows.waiting(); msg != nil && !writeEvent(w, rc, msg) {
			return
		}
	}

	beat := time.NewTicker(s.heartbeat)
	defer beat.Stop()
	var n uint64 // ids count events on this connection only
	var buf []byte
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			n++
			buf = fmt.Appendf(buf[:0], "id: %d\n%s", n, msg)
			if !writeEvent(w, rc, buf) {
				return
			}
		case <-beat.C:
			if !s.stillAllowed(r) {
				return
			}
			if !writeEvent(w, rc, []byte(": ping\n\n")) {
				return
			}
		}
	}
}

// stillAllowed reports whether the session or key r came with still works.
func (s *Server) stillAllowed(r *http.Request) bool {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Via == auth.ViaKey {
		return s.keys.Exists(r.Context(), p.KeyID) == nil
	}
	return s.sessions.Check(r.Context(), s.sessionToken(r)) == nil
}

func writeEvent(w http.ResponseWriter, rc *http.ResponseController, b []byte) bool {
	rc.SetWriteDeadline(time.Now().Add(eventWriteTimeout))
	if _, err := w.Write(b); err != nil {
		return false
	}
	return rc.Flush() == nil
}

// EndStreams closes every open event stream. Register it with
// http.Server.RegisterOnShutdown so a shutdown does not wait for them.
func (s *Server) EndStreams() { s.hub.close() }
