package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
)

type commandStub struct {
	state engine.MatchState
	err   error
	got   engine.MatchCommand
}

func (stub *commandStub) Command(_ context.Context, command engine.MatchCommand) (engine.MatchState, error) {
	stub.got = command
	return stub.state, stub.err
}

func TestRendererAssemblesStartupFrameAndVMTrace(t *testing.T) {
	world, err := engine.NewWorld(3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := world.AddEntity(engine.Entity{
		ID: 1, Name: "wizard", Kind: "wizard", Pos: engine.Vec2{},
		Stats:   engine.Stats{Health: 45, MaxHealth: 120, Wisdom: 80, Attack: 10},
		Scripts: []string{"startup"},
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
	_, _, _, clientID, messages := renderer.subscribe(0)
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

	handler := renderer.Handler(nil)
	for path, content := range map[string]string{"/": "Bytecode Engine", "/styles.css": "--mint", "/app.js": "EventSource"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), content) {
			t.Fatalf("GET %s: status=%d body missing %q", path, response.Code, content)
		}
	}
	for path, content := range map[string]string{"/": "match-controls", "/app.js": "/api/match/commands"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), content) {
			t.Fatalf("GET %s: status=%d body missing %q", path, response.Code, content)
		}
	}
	root := httptest.NewRecorder()
	handler.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "/", nil))
	for _, content := range []string{
		`value="continuous"`, `value="step"`, `value="100"`, `value="250"`,
		`value="500"`, `value="1000"`, `value="2000"`, `tick-speed-control`, `custom-tick-speed`,
		`entity-configuration`, `entity-editor`, `Fighters before start`, `+ Add entity`,
	} {
		if !strings.Contains(root.Body.String(), content) {
			t.Errorf("dashboard HTML missing %q", content)
		}
	}
	app := httptest.NewRecorder()
	handler.ServeHTTP(app, httptest.NewRequest(http.MethodGet, "/app.js", nil))
	for _, content := range []string{`command = {action: 'reset'}`, `mode === 'continuous'`, `source.addEventListener('reset'`, `readEntityConfiguration()`, `commitEntityEditor()`, `scripts:`} {
		if !strings.Contains(app.Body.String(), content) {
			t.Errorf("dashboard JavaScript missing %q", content)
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
	if !strings.Contains(body, "event: catalog") || !strings.Contains(body, "event: control") || !strings.Contains(body, "id: 1\nevent: frame") {
		t.Fatalf("unexpected SSE replay: %q", body)
	}
	if response.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("unexpected SSE content type %q", response.Header().Get("Content-Type"))
	}
}

func TestHTTPMatchCommandsValidateAndMapErrors(t *testing.T) {
	renderer := New(nil, nil)
	stub := &commandStub{state: engine.MatchState{
		Status: engine.MatchRunning, Mode: engine.MatchContinuous, TickMS: 250,
	}}
	handler := renderer.Handler(stub)
	request := httptest.NewRequest(http.MethodPost, "/api/match/commands", strings.NewReader(
		`{"action":"start","mode":"continuous","tick_ms":250,"entities":[{"id":1,"name":"bot","kind":"human","x":2,"y":3,"health":80,"wisdom":40,"attack":9,"scripts":["heal"]}]}`,
	))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || stub.got.Action != engine.MatchStart || stub.got.TickMS != 250 || len(stub.got.Entities) != 1 || len(stub.got.Entities[0].Scripts) != 1 {
		t.Fatalf("valid command: status=%d command=%+v body=%q", response.Code, stub.got, response.Body.String())
	}
	var state engine.MatchState
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil || state != stub.state {
		t.Fatalf("response state=%+v err=%v", state, err)
	}

	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/api/match/commands", strings.NewReader(
		`{"action":"start","extra":true}`,
	)))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid JSON status=%d body=%q", invalid.Code, invalid.Body.String())
	}

	stub.err = errors.Join(engine.ErrInvalidMatchState, errors.New("already started"))
	conflict := httptest.NewRecorder()
	handler.ServeHTTP(conflict, httptest.NewRequest(http.MethodPost, "/api/match/commands", strings.NewReader(
		`{"action":"start","mode":"step"}`,
	)))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status=%d body=%q", conflict.Code, conflict.Body.String())
	}

	stub.err = engine.ErrInvalidMatchCommand
	badCommand := httptest.NewRecorder()
	handler.ServeHTTP(badCommand, httptest.NewRequest(http.MethodPost, "/api/match/commands", strings.NewReader(
		`{"action":"unknown"}`,
	)))
	if badCommand.Code != http.StatusBadRequest {
		t.Fatalf("bad command status=%d body=%q", badCommand.Code, badCommand.Body.String())
	}

	stub.err = nil
	stub.state = engine.MatchState{Status: engine.MatchIdle, Mode: engine.MatchContinuous, TickMS: 500}
	reset := httptest.NewRecorder()
	handler.ServeHTTP(reset, httptest.NewRequest(http.MethodPost, "/api/match/commands", strings.NewReader(
		`{"action":"reset"}`,
	)))
	if reset.Code != http.StatusOK || stub.got.Action != engine.MatchReset {
		t.Fatalf("reset status=%d command=%+v body=%q", reset.Code, stub.got, reset.Body.String())
	}
}

func TestCatalogIncludesEditableEntityDefaults(t *testing.T) {
	defaults := []engine.EntitySetup{
		{ID: 1, Name: "manual", Kind: "human", X: 2, Y: 3, Health: 80, Wisdom: 50, Attack: 12},
		{ID: 2, Name: "bot", Kind: "goblin", X: 4, Y: 5, Health: 40, Wisdom: 10, Attack: 7, Scripts: []string{"heal"}},
	}
	renderer := New(nil, nil, defaults)
	catalogJSON, _, _, clientID, _ := renderer.subscribe(0)
	renderer.unsubscribe(clientID)
	var catalog catalogDTO
	if err := json.Unmarshal(catalogJSON, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Entities) != 2 || catalog.Entities[0].Name != "manual" || len(catalog.Entities[0].Scripts) != 0 || len(catalog.Entities[1].Scripts) != 1 {
		t.Fatalf("catalog entities = %+v", catalog.Entities)
	}
}

func TestControlStateIsCurrentAndBroadcastToEveryTab(t *testing.T) {
	renderer := New(nil, nil)
	_, initial, _, firstID, firstMessages := renderer.subscribe(0)
	_, _, _, secondID, secondMessages := renderer.subscribe(0)
	defer renderer.unsubscribe(firstID)
	defer renderer.unsubscribe(secondID)
	var initialState engine.MatchState
	if err := json.Unmarshal(initial, &initialState); err != nil || initialState.Status != engine.MatchIdle || initialState.TickMS != 500 {
		t.Fatalf("initial control=%+v err=%v", initialState, err)
	}

	want := engine.MatchState{Status: engine.MatchPaused, Mode: engine.MatchContinuous, TickMS: 1000}
	renderer.ObserveMatchState(want)
	for index, messages := range []<-chan streamMessage{firstMessages, secondMessages} {
		select {
		case message := <-messages:
			var got engine.MatchState
			if message.event != "control" {
				t.Fatalf("client %d event=%q, want control", index, message.event)
			}
			if err := json.Unmarshal(message.data, &got); err != nil || got != want {
				t.Fatalf("client %d state=%+v err=%v", index, got, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("client %d did not receive control update", index)
		}
	}
	renderer.mu.Lock()
	historyLength := len(renderer.history)
	renderer.mu.Unlock()
	if historyLength != 0 {
		t.Fatalf("control update added %d entries to frame history", historyLength)
	}
}

func TestMatchResetClearsFrameHistoryAndNotifiesTabs(t *testing.T) {
	renderer := New(nil, nil)
	renderer.Render(1, emptySnapshot(t))
	renderer.Observe(engine.Observation{Kind: engine.ObservationRenderCompleted, Tick: 1, Phase: engine.PhaseRender})
	_, _, _, clientID, messages := renderer.subscribe(0)
	defer renderer.unsubscribe(clientID)

	renderer.ObserveMatchReset()
	select {
	case message := <-messages:
		if message.event != "reset" {
			t.Fatalf("event=%q, want reset", message.event)
		}
	case <-time.After(time.Second):
		t.Fatal("connected tab did not receive reset")
	}
	renderer.mu.Lock()
	historyLength := len(renderer.history)
	pendingTick := renderer.pending.Tick
	renderer.mu.Unlock()
	if historyLength != 0 || pendingTick != 0 {
		t.Fatalf("after reset history=%d pending tick=%d", historyLength, pendingTick)
	}
	_, _, replay, newClientID, _ := renderer.subscribe(0)
	renderer.unsubscribe(newClientID)
	if len(replay) != 0 {
		t.Fatalf("new tab received %d frames from the previous match", len(replay))
	}
	renderer.Render(0, emptySnapshot(t))
	renderer.Observe(engine.Observation{Kind: engine.ObservationRenderCompleted, Tick: 0, Phase: engine.PhaseRender})
	_, _, replay, reconnectID, _ := renderer.subscribe(1)
	renderer.unsubscribe(reconnectID)
	if len(replay) != 1 || replay[0].id != 2 {
		t.Fatalf("new match replay=%+v, want frame id 2", replay)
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
