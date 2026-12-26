package api

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/Nbilfr/sampai/internal/auth"
)

// hub passes "this app changed" on to the dashboards that show it.
type hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func (h *hub) subscribe(app string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[app] == nil {
		h.subs[app] = map[chan struct{}]struct{}{}
	}
	h.subs[app][ch] = struct{}{}
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[app], ch)
		if len(h.subs[app]) == 0 {
			delete(h.subs, app)
		}
	}
}

func (h *hub) publish(app string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for a, subs := range h.subs {
		if app != "" && app != a {
			continue
		}
		for ch := range subs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
}

// live is a server-sent event stream. An event carries no data, only the news
// that there is something to fetch, so it can never leak across teams.
func (s *Server) live(w http.ResponseWriter, r *http.Request) error {
	if _, err := s.app(r, auth.Viewer); err != nil {
		return err
	}
	ch, stop := s.hub.subscribe(r.PathValue("app"))
	defer stop()
	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	send := func(line string) bool {
		rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if _, err := fmt.Fprint(w, line); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 3000\n\n") {
		return nil
	}
	beat := time.NewTicker(20 * time.Second)
	defer beat.Stop()
	// Membership can be withdrawn while the stream is open.
	end := time.NewTimer(10 * time.Minute)
	defer end.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-s.closing:
			return nil
		case <-end.C:
			return nil
		case <-beat.C:
			if !send(": hidup\n\n") {
				return nil
			}
		case <-ch:
			if !send("event: berubah\ndata: 1\n\n") {
				return nil
			}
			select { // at most three refreshes per second
			case <-time.After(330 * time.Millisecond):
			case <-r.Context().Done():
				return nil
			case <-s.closing:
				return nil
			}
		}
	}
}
