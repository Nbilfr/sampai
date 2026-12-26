// Package receiver is a webhook consumer that behaves well or badly on
// request, so that deliveries, retries and the breaker can be seen at work.
package receiver

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/Nbilfr/sampai/internal/store"
	"github.com/Nbilfr/sampai/internal/webhook"
)

const maxBody = 512 << 10

type Handler struct {
	Store *store.Store
	Log   *slog.Logger
}

func respond(mode string) (status int, delay time.Duration) {
	switch mode {
	case "tolak":
		return http.StatusInternalServerError, 0
	case "lambat":
		return http.StatusOK, time.Duration(1500+rand.IntN(1500)) * time.Millisecond
	case "sibuk":
		return http.StatusTooManyRequests, 0
	case "acak":
		if rand.IntN(2) == 0 {
			return http.StatusBadGateway, 0
		}
	}
	return http.StatusOK, time.Duration(20+rand.IntN(120)) * time.Millisecond
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rec, err := h.Store.Receiver(r.Context(), r.PathValue("token"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		h.Log.Error("receiver", "error", err)
		http.Error(w, "gangguan", http.StatusServiceUnavailable)
		return
	}
	if c := r.Header.Get(webhook.HeaderChallenge); c != "" {
		w.Header().Set(webhook.HeaderResponse, rec.Secrets[0].ChallengeResponse(c))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "isi terlalu besar", http.StatusRequestEntityTooLarge)
		return
	}
	// Only signed requests are stored, otherwise anyone with the address could
	// fill the table.
	if err := rec.Secrets[0].Verify(r.Header, body, time.Now()); err != nil {
		http.Error(w, "tanda tangan tidak cocok", http.StatusUnauthorized)
		return
	}
	status, delay := respond(rec.Mode)
	select {
	case <-time.After(delay):
	case <-r.Context().Done():
		return
	}
	var msg struct{ Type string }
	json.Unmarshal(body, &msg)
	if err := h.Store.AddReceipt(r.Context(), rec.Token, store.Receipt{
		WebhookID: r.Header.Get(webhook.HeaderID), EventType: msg.Type, SignatureOK: true, Responded: status,
	}); err != nil {
		h.Log.Error("receipt", "error", err)
	}
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "15")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{"diterima": status < 300, "perilaku": rec.Mode})
}
