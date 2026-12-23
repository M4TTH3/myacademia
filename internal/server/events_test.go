package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"myacademia/internal/vault"
)

// readEvent reads the stream until the next "change" event and returns its
// data and id.
func readEvent(t *testing.T, sc *bufio.Scanner) (changeEvent, string) {
	t.Helper()
	event, id := "", ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && event == "change":
			var e changeEvent
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e); err != nil {
				t.Fatalf("bad event data %q: %v", line, err)
			}
			return e, id
		}
	}
	t.Fatalf("stream ended: %v", sc.Err())
	return changeEvent{}, ""
}

func TestEventStream(t *testing.T) {
	ts := newTestServer(t)
	s := ts.signIn()
	agent, _ := ts.createKey(s, "claude", false)
	srv := httptest.NewServer(ts.s)
	defer srv.Close()

	// Not signed in: refused.
	resp, err := http.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous stream: %d", resp.StatusCode)
	}

	// A change before the stream opens is not counted in its ids.
	expect(t, ts.do(req{method: "POST", path: "/api/folders/early", session: s}), http.StatusCreated)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
	r.AddCookie(s.cookie)
	resp, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q", cc)
	}
	sc := bufio.NewScanner(resp.Body)

	// A write with an API key is seen by the browser's stream, with the actor.
	w := ts.do(req{method: "PUT", path: "/api/files/a/Note.md", key: agent, body: map[string]string{"content": "# Note\n"}})
	expect(t, w, http.StatusCreated)
	var written struct{ Hash string }
	json.Unmarshal(w.Body.Bytes(), &written)
	e, id := readEvent(t, sc)
	if e.Op != "create" || e.Path != "a/Note.md" || e.Hash != written.Hash || e.Actor != "key:claude" || e.Folder || id != "1" {
		t.Fatalf("create event = %+v, id %q", e, id)
	}

	w = ts.do(req{method: "PUT", path: "/api/files/a/Note.md", session: s, body: map[string]string{"content": "# Note\n\nMore.\n", "baseHash": written.Hash}})
	expect(t, w, http.StatusOK)
	if e, id := readEvent(t, sc); e.Op != "write" || e.Actor != "web" || e.Hash == written.Hash || id != "2" {
		t.Fatalf("write event = %+v, id %q", e, id)
	}

	expect(t, ts.do(req{method: "POST", path: "/api/move", session: s, body: map[string]string{"from": "a", "to": "b"}}), http.StatusOK)
	if e, _ := readEvent(t, sc); e.Op != "move" || e.Path != "a" || e.To != "b" || !e.Folder {
		t.Fatalf("move event = %+v", e)
	}

	expect(t, ts.do(req{method: "DELETE", path: "/api/files/b", session: s}), http.StatusOK)
	if e, _ := readEvent(t, sc); e.Op != "delete" || e.Path != "b" || e.To != ".trash/b" {
		t.Fatalf("delete event = %+v", e)
	}

	// Shutting down ends the stream rather than holding it open.
	ts.s.EndStreams()
	done := make(chan struct{})
	go func() {
		for sc.Scan() {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream still open after EndStreams")
	}
	resp2, err := http.DefaultClient.Do(r.Clone(ctx))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("stream after EndStreams: %d", resp2.StatusCode)
	}
}

// A stream that stops reading is dropped instead of blocking vault changes.
func TestEventHubDropsSlowStream(t *testing.T) {
	h := newEventHub()
	ch, ok := h.subscribe(false)
	if !ok {
		t.Fatal("subscribe refused")
	}
	for range eventBuffer + 1 {
		h.publish(context.Background(), vault.Change{Actor: "web", Op: vault.OpWrite, Path: "a.md", Hash: "00"})
	}
	n := 0
	for range ch {
		n++
	}
	if n != eventBuffer {
		t.Fatalf("got %d buffered events, want %d before the drop", n, eventBuffer)
	}
	for range maxEventStreams {
		if _, ok := h.subscribe(false); !ok {
			t.Fatal("refused below the cap")
		}
	}
	if _, ok := h.subscribe(false); ok {
		t.Fatal("accepted above the cap")
	}
}

// A stream ends soon after the sign-in or key it was opened with does.
func TestEventStreamEndsWithAccess(t *testing.T) {
	ts := newTestServer(t)
	ts.s.heartbeat = 20 * time.Millisecond
	owner, other := ts.signIn(), ts.signIn()
	token, key := ts.createKey(owner, "claude", true)
	srv := httptest.NewServer(ts.s)
	defer srv.Close()

	open := func(auth func(*http.Request)) *http.Response {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(cancel)
		r, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/events", nil)
		auth(r)
		resp, err := http.DefaultClient.Do(r)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("stream: %v %v", resp, err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	stays := bufio.NewScanner(open(func(r *http.Request) { r.AddCookie(owner.cookie) }).Body)
	bySession := open(func(r *http.Request) { r.AddCookie(other.cookie) })
	byKey := open(func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) })

	expect(t, ts.do(req{method: "POST", path: "/api/auth/signout", session: other}), http.StatusNoContent)
	expect(t, ts.do(req{method: "DELETE", path: "/api/keys/" + strconv.FormatInt(key.ID, 10), session: owner}), http.StatusNoContent)
	for name, resp := range map[string]*http.Response{"signed out": bySession, "revoked": byKey} {
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Errorf("the %s stream did not end: %v", name, err)
		}
	}
	expect(t, ts.do(req{method: "POST", path: "/api/folders/late", session: owner}), http.StatusCreated)
	if e, _ := readEvent(t, stays); e.Path != "late" {
		t.Errorf("the stream still signed in got %+v", e)
	}
}
