package test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Nbilfr/sampai/internal/ids"
	"github.com/Nbilfr/sampai/internal/store"
)

// TestThroughput prints how fast messages are stored and delivered. It runs
// only with UKUR=1, since the numbers say more about the machine than the code.
func TestThroughput(t *testing.T) {
	if os.Getenv("UKUR") == "" {
		t.Skip("set UKUR=1 to measure")
	}
	const messages, senders = 5000, 16
	var got atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		got.Add(1)
	}))
	defer target.Close()
	s := start(t)
	c := s.signUpWithApp("Ukur", "standar")
	c.endpoint(s.st, target.URL, 50)
	begin := time.Now()
	var next atomic.Int64
	var wg sync.WaitGroup
	for range senders {
		wg.Go(func() {
			for next.Add(1) <= messages {
				// Below HTTP, where one app may send 100 messages per second.
				_, err := s.st.Accept(context.Background(), store.NewMessage{AppID: c.app, ID: ids.New("psn"), EventType: "uji",
					Body: []byte(`{"type":"uji","data":{"n":1}}`), CreatedAt: time.Now()})
				if err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
	if t.Failed() {
		return
	}
	stored := time.Since(begin)
	begin = time.Now()
	work(t, s.st, 64)
	eventually(t, time.Minute, "all delivered", func() bool { return got.Load() >= messages })
	sent := time.Since(begin)
	t.Logf("stored %.0f/s, delivered %.0f/s", messages/stored.Seconds(), messages/sent.Seconds())
}
