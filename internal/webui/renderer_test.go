package webui

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
)

func TestRendererAssemblesStartupFrameAndVMTrace(t *testing.T) {
	world, err := engine.NewWorld(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := world.AddEntity(engine.Entity{
		ID: 1, Name: "wizard", Kind: "wizard", Pos: engine.Vec2{},
		Stats: engine.Stats{Health: 45, MaxHealth: 120, Wisdom: 80, Attack: 10},
	}); err != nil {
		t.Fatal(err)
	}
	program, err := bytecode.NewProgram("startup", bytecode.StartTrigger(),
		bytecode.PushInt(1), bytecode.PlaySound(),
		bytecode.PushEntity(1), bytecode.PushInt(50), bytecode.PushInt(50),
		bytecode.Add(), bytecode.SetHealth(),
	)
	if err != nil {
		t.Fatal(err)
	}
	renderer := New([]*bytecode.Program{program}, nil)
	gameEngine, err := engine.New(world, engine.Config{
		Renderer: renderer, Observer: renderer, Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(bytecode.NewRuntime([]*bytecode.Program{program}, nil, renderer))
	gameEngine.Start()

	renderer.mu.Lock()
	if len(renderer.history) != 1 {
		renderer.mu.Unlock()
		t.Fatalf("got %d frames, want 1", len(renderer.history))
	}
	data := append([]byte(nil), renderer.history[0].data...)
	renderer.mu.Unlock()
	var frame frameDTO
	if err := json.Unmarshal(data, &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Tick != 0 || frame.Width != 3 || len(frame.Entities) != 1 || frame.Entities[0].Health != 100 {
		t.Fatalf("unexpected world frame: %+v", frame)
	}
	if len(frame.Executions) != 1 || !frame.Executions[0].Applied {
		t.Fatalf("unexpected executions: %+v", frame.Executions)
	}
	foundAdd := false
	for _, step := range frame.Executions[0].Steps {
		if step.Opcode == "add" {
			foundAdd = len(step.StackBefore) == 3 && len(step.StackAfter) == 2 && step.StackAfter[1] == 100
		}
	}
	if !foundAdd {
		t.Fatalf("missing arithmetic stack transition: %+v", frame.Executions[0].Steps)
	}
	if len(frame.Batches) != 1 || len(frame.Batches[0].Effects) != 1 || frame.Batches[0].Effects[0].Kind != "sound" {
		t.Fatalf("unexpected startup batch: %+v", frame.Batches)
	}
}

func TestRendererBoundsHistoryAndDisconnectsSlowClient(t *testing.T) {
	renderer := New(nil, nil)
	_, _, clientID, messages := renderer.subscribe(0)
	for tick := 0; tick < historyLimit+20; tick++ {
		renderer.Render(uint64(tick), emptySnapshot(t))
		renderer.Observe(engine.Observation{
			Kind: engine.ObservationRenderCompleted, Tick: uint64(tick), Phase: engine.PhaseRender,
		})
	}
	renderer.mu.Lock()
	historyLength := len(renderer.history)
	_, connected := renderer.clients[clientID]
	firstID := renderer.history[0].id
	renderer.mu.Unlock()
	if historyLength != historyLimit || firstID != 21 {
		t.Fatalf("history len=%d first=%d, want %d and 21", historyLength, firstID, historyLimit)
	}
	if connected {
		t.Fatal("slow client remained connected after its queue filled")
	}
	count := 0
	for range messages {
		count++
	}
	if count != clientQueueSize {
		t.Fatalf("slow client received %d queued messages, want %d", count, clientQueueSize)
	}
}

func TestHTTPAssetsHealthAndSSEReplay(t *testing.T) {
	renderer := New(nil, nil)
	renderer.Render(0, emptySnapshot(t))
	renderer.Observe(engine.Observation{Kind: engine.ObservationRenderCompleted, Phase: engine.PhaseRender})

	handler := renderer.Handler()
	for path, content := range map[string]string{"/": "Bytecode Engine", "/styles.css": "--mint", "/app.js": "EventSource"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), content) {
			t.Fatalf("GET %s: status=%d body missing %q", path, response.Code, content)
		}
	}
	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK || health.Body.String() != "ok\n" {
		t.Fatalf("health response: %d %q", health.Code, health.Body.String())
	}

	request := httptest.NewRequest(http.MethodGet, "/events", nil)
	request.Header.Set("Last-Event-ID", "0")
	ctx, cancel := context.WithCancel(request.Context())
	cancel()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request.WithContext(ctx))
	body := response.Body.String()
	if !strings.Contains(body, "event: catalog") || !strings.Contains(body, "id: 1\nevent: frame") {
		t.Fatalf("unexpected SSE replay: %q", body)
	}
	if response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("unexpected SSE content type %q", response.Header().Get("Content-Type"))
	}
}

func emptySnapshot(t *testing.T) engine.Snapshot {
	t.Helper()
	world, err := engine.NewWorld(2, 2)
	if err != nil {
		t.Fatal(err)
	}
	return world.Snapshot()
}
