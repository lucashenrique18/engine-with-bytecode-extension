package webui

import (
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
)

//go:embed assets/*
var assetFiles embed.FS

// Handler returns the dashboard, health check, and event stream routes.
func (renderer *Renderer) Handler() http.Handler {
	assets, err := fs.Sub(assetFiles, "assets")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(response http.ResponseWriter, _ *http.Request) {
		response.Header().Set("Content-Type", "text/plain; charset=utf-8")
		response.WriteHeader(http.StatusOK)
		_, _ = response.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /events", renderer.serveEvents)
	mux.Handle("GET /", withSecurityHeaders(http.FileServer(http.FS(assets))))
	return mux
}

func (renderer *Renderer) serveEvents(response http.ResponseWriter, request *http.Request) {
	flusher, ok := response.(http.Flusher)
	if !ok {
		http.Error(response, "streaming is unsupported", http.StatusInternalServerError)
		return
	}
	lastID := uint64(0)
	if raw := strings.TrimSpace(request.Header.Get("Last-Event-ID")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil {
			lastID = parsed
		}
	}

	catalog, replay, clientID, messages := renderer.subscribe(lastID)
	defer renderer.unsubscribe(clientID)
	response.Header().Set("Content-Type", "text/event-stream")
	response.Header().Set("Cache-Control", "no-cache")
	response.Header().Set("Connection", "keep-alive")
	response.Header().Set("X-Accel-Buffering", "no")
	if _, err := fmt.Fprintf(response, "event: catalog\ndata: %s\n\n", catalog); err != nil {
		return
	}
	for _, message := range replay {
		if !writeFrame(response, message) {
			return
		}
	}
	flusher.Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case message, open := <-messages:
			if !open || !writeFrame(response, message) {
				return
			}
			flusher.Flush()
		}
	}
}

func writeFrame(response http.ResponseWriter, message streamMessage) bool {
	_, err := fmt.Fprintf(response, "id: %d\nevent: frame\ndata: %s\n\n", message.id, message.data)
	return err == nil
}

func (renderer *Renderer) subscribe(lastID uint64) ([]byte, []streamMessage, uint64, <-chan streamMessage) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	replay := make([]streamMessage, 0, len(renderer.history))
	for _, message := range renderer.history {
		if message.id > lastID {
			replay = append(replay, streamMessage{id: message.id, data: append([]byte(nil), message.data...)})
		}
	}
	renderer.nextClient++
	id := renderer.nextClient
	channel := make(chan streamMessage, clientQueueSize)
	renderer.clients[id] = channel
	return append([]byte(nil), renderer.catalog...), replay, id, channel
}

func (renderer *Renderer) unsubscribe(id uint64) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	channel, exists := renderer.clients[id]
	if !exists {
		return
	}
	delete(renderer.clients, id)
	close(channel)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("X-Content-Type-Options", "nosniff")
		response.Header().Set("Referrer-Policy", "no-referrer")
		response.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'")
		next.ServeHTTP(response, request)
	})
}
