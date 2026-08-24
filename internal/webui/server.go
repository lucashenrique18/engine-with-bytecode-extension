package webui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"bytecode-example/internal/engine"
)

//go:embed assets/*
var assetFiles embed.FS

type matchCommander interface {
	Command(context.Context, engine.MatchCommand) (engine.MatchState, error)
}

// Handler returns the dashboard, match command, health check, and event stream routes.
func (renderer *Renderer) Handler(commander matchCommander) http.Handler {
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
	mux.HandleFunc("POST /api/match/commands", func(response http.ResponseWriter, request *http.Request) {
		renderer.serveCommand(response, request, commander)
	})
	mux.Handle("GET /", withSecurityHeaders(http.FileServer(http.FS(assets))))
	return mux
}

func (renderer *Renderer) serveCommand(response http.ResponseWriter, request *http.Request, commander matchCommander) {
	if commander == nil {
		writeJSON(response, http.StatusServiceUnavailable, map[string]string{"error": "match controller is unavailable"})
		return
	}
	request.Body = http.MaxBytesReader(response, request.Body, 64<<10)
	decoder := json.NewDecoder(request.Body)
	decoder.DisallowUnknownFields()
	var command engine.MatchCommand
	if err := decoder.Decode(&command); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid command: %v", err)})
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		message := "multiple JSON values"
		if err != nil {
			message = err.Error()
		}
		writeJSON(response, http.StatusBadRequest, map[string]string{"error": "invalid command: " + message})
		return
	}

	state, err := commander.Command(request.Context(), command)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, engine.ErrInvalidMatchCommand) {
			status = http.StatusBadRequest
		} else if errors.Is(err, engine.ErrInvalidMatchState) {
			status = http.StatusConflict
		}
		writeJSON(response, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(response, http.StatusOK, state)
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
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

	catalog, control, replay, clientID, messages := renderer.subscribe(lastID)
	defer renderer.unsubscribe(clientID)
	response.Header().Set("Content-Type", "text/event-stream")
	response.Header().Set("Cache-Control", "no-cache")
	response.Header().Set("Connection", "keep-alive")
	response.Header().Set("X-Accel-Buffering", "no")
	if _, err := fmt.Fprintf(response, "event: catalog\ndata: %s\n\n", catalog); err != nil {
		return
	}
	if _, err := fmt.Fprintf(response, "event: control\ndata: %s\n\n", control); err != nil {
		return
	}
	for _, message := range replay {
		if !writeStreamMessage(response, message) {
			return
		}
	}
	flusher.Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case message, open := <-messages:
			if !open || !writeStreamMessage(response, message) {
				return
			}
			flusher.Flush()
		}
	}
}

func writeStreamMessage(response http.ResponseWriter, message streamMessage) bool {
	var err error
	if message.id > 0 {
		_, err = fmt.Fprintf(response, "id: %d\nevent: %s\ndata: %s\n\n", message.id, message.event, message.data)
	} else {
		_, err = fmt.Fprintf(response, "event: %s\ndata: %s\n\n", message.event, message.data)
	}
	return err == nil
}

func (renderer *Renderer) subscribe(lastID uint64) ([]byte, []byte, []streamMessage, uint64, <-chan streamMessage) {
	renderer.mu.Lock()
	defer renderer.mu.Unlock()
	replay := make([]streamMessage, 0, len(renderer.history))
	for _, message := range renderer.history {
		if message.id > lastID {
			replay = append(replay, streamMessage{event: message.event, id: message.id, data: append([]byte(nil), message.data...)})
		}
	}
	renderer.nextClient++
	id := renderer.nextClient
	channel := make(chan streamMessage, clientQueueSize)
	renderer.clients[id] = channel
	return append([]byte(nil), renderer.catalog...), append([]byte(nil), renderer.control...), replay, id, channel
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
