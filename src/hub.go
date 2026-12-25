package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Hub pushes live events to every open browser.
type Hub struct {
	mu    sync.Mutex
	subs  map[chan []byte]struct{}
	dirty chan struct{}
}

func newHub() *Hub {
	return &Hub{subs: map[chan []byte]struct{}{}, dirty: make(chan struct{}, 1)}
}

func (h *Hub) broadcast(kind string, data any) {
	b, err := json.Marshal(map[string]any{"type": kind, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- b:
		default: // a stalled browser is dropped and reconnects on its own
			close(c)
			delete(h.subs, c)
		}
	}
}

func (h *Hub) markState() {
	select {
	case h.dirty <- struct{}{}:
	default:
	}
}

// stateLoop coalesces bursts of game updates into at most two pushes per second.
func (h *Hub) stateLoop(ctx context.Context, snap func() Snapshot) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.dirty:
		case <-tick.C:
		}
		h.broadcast("state", snap())
		time.Sleep(500 * time.Millisecond)
	}
}

func (s *server) events(w http.ResponseWriter, r *http.Request, a *Admin) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ch := make(chan []byte, 256)
	first, _ := json.Marshal(map[string]any{"type": "state", "data": s.game.snapshot()})
	ch <- first
	ch <- []byte(`{"type":"updates"}`)
	ch <- []byte(`{"type":"backups"}`)
	s.hub.mu.Lock()
	s.hub.subs[ch] = struct{}{}
	s.hub.mu.Unlock()
	defer func() {
		s.hub.mu.Lock()
		if _, ok := s.hub.subs[ch]; ok {
			delete(s.hub.subs, ch)
			close(ch)
		}
		s.hub.mu.Unlock()
	}()
	ctx := c.CloseRead(r.Context())
	check := time.NewTicker(30 * time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			wc, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Write(wc, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		case <-check.C:
			if s.current(r) == nil {
				c.Close(websocket.StatusPolicyViolation, "session ended")
				return
			}
			pc, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(pc)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
