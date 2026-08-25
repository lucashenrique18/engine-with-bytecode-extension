package engine

import (
	"context"
	"errors"
	"io"
	"log"
	"sync"
	"testing"
	"time"
)

type matchStateRecorder struct {
	mu     sync.Mutex
	states []MatchState
}

func (recorder *matchStateRecorder) ObserveMatchState(state MatchState) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.states = append(recorder.states, state)
}

type controllableClock struct {
	created chan *controllableTicker
}

type controllableTicker struct {
	channel chan time.Time
	mu      sync.Mutex
	stopped bool
}

func newControllableClock() *controllableClock {
	return &controllableClock{created: make(chan *controllableTicker, 4)}
}

func (clock *controllableClock) NewTicker(time.Duration) Ticker {
	ticker := &controllableTicker{channel: make(chan time.Time, 1)}
	clock.created <- ticker
	return ticker
}

func (ticker *controllableTicker) C() <-chan time.Time { return ticker.channel }
func (ticker *controllableTicker) Stop() {
	ticker.mu.Lock()
	ticker.stopped = true
	ticker.mu.Unlock()
}
func (ticker *controllableTicker) isStopped() bool {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.stopped
}

type tickSignalSystem struct{ ticks chan uint64 }

func (system tickSignalSystem) Update(_ *Context, tick uint64) error {
	system.ticks <- tick
	return nil
}

type failingSystem struct{ err error }

func (system failingSystem) Update(*Context, uint64) error { return system.err }

type damageAndStopSystem struct{}

func (damageAndStopSystem) Update(ctx *Context, _ uint64) error {
	if err := ctx.Apply([]Command{Damage(2, 1, 10)}); err != nil {
		return err
	}
	ctx.Stop()
	return nil
}

func TestMatchControllerStepModeStartsAtZeroAndAdvancesOnce(t *testing.T) {
	controller, gameEngine, cancel, runErrors := newTestMatchController(t, nil, nil)
	defer stopTestMatchController(t, cancel, runErrors)

	state, err := controller.Command(context.Background(), MatchCommand{
		Action: MatchStart, Mode: MatchStep,
	})
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != MatchPaused || state.Mode != MatchStep || gameEngine.TickNumber() != 0 {
		t.Fatalf("unexpected state after start: state=%+v tick=%d", state, gameEngine.TickNumber())
	}
	if state.TickMS != 0 {
		t.Fatalf("step mode exposed tick_ms=%d", state.TickMS)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep}); !errors.Is(err, ErrInvalidMatchState) {
		t.Fatalf("second start error = %v, want invalid state", err)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchNext}); err != nil {
		t.Fatal(err)
	}
	if gameEngine.TickNumber() != 1 || controller.State().Status != MatchPaused {
		t.Fatalf("step produced tick=%d state=%+v", gameEngine.TickNumber(), controller.State())
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchPause}); !errors.Is(err, ErrInvalidMatchState) {
		t.Fatalf("pause in step mode error = %v, want invalid state", err)
	}
}

func TestMatchControllerContinuousPauseAndResume(t *testing.T) {
	clock := newControllableClock()
	tickSignals := make(chan uint64, 2)
	controller, _, cancel, runErrors := newTestMatchController(t, clock, tickSignalSystem{ticks: tickSignals})
	defer stopTestMatchController(t, cancel, runErrors)

	state, err := controller.Command(context.Background(), MatchCommand{
		Action: MatchStart, Mode: MatchContinuous, TickMS: 250,
	})
	if err != nil || state.Status != MatchRunning {
		t.Fatalf("start state=%+v err=%v", state, err)
	}
	firstTicker := <-clock.created
	firstTicker.channel <- time.Now()
	if tick := <-tickSignals; tick != 1 {
		t.Fatalf("first clock tick = %d, want 1", tick)
	}

	state, err = controller.Command(context.Background(), MatchCommand{Action: MatchPause})
	if err != nil || state.Status != MatchPaused || !firstTicker.isStopped() {
		t.Fatalf("pause state=%+v stopped=%v err=%v", state, firstTicker.isStopped(), err)
	}
	firstTicker.channel <- time.Now()
	select {
	case tick := <-tickSignals:
		t.Fatalf("paused controller processed tick %d", tick)
	case <-time.After(20 * time.Millisecond):
	}

	state, err = controller.Command(context.Background(), MatchCommand{Action: MatchResume})
	if err != nil || state.Status != MatchRunning {
		t.Fatalf("resume state=%+v err=%v", state, err)
	}
	secondTicker := <-clock.created
	if secondTicker == firstTicker {
		t.Fatal("resume reused the stopped ticker")
	}
	secondTicker.channel <- time.Now()
	if tick := <-tickSignals; tick != 2 {
		t.Fatalf("second clock tick = %d, want 2", tick)
	}
}

func TestMatchControllerValidatesStartAndSerializesConcurrentStarts(t *testing.T) {
	invalid := []MatchCommand{
		{Action: "unknown"},
		{Action: MatchPause, Entities: []EntitySetup{{ID: 1}}},
		{Action: MatchStart, Mode: "unknown", TickMS: 500},
		{Action: MatchStart, Mode: MatchStep, TickMS: 500},
		{Action: MatchStart, Mode: MatchContinuous},
		{Action: MatchStart, Mode: MatchContinuous, TickMS: 99},
		{Action: MatchStart, Mode: MatchContinuous, TickMS: 10001},
		{Action: MatchStart, Mode: MatchContinuous, TickMS: 1<<62 + 100},
	}
	for _, command := range invalid {
		controller, _, cancel, runErrors := newTestMatchController(t, nil, nil)
		if _, err := controller.Command(context.Background(), command); !errors.Is(err, ErrInvalidMatchCommand) {
			t.Errorf("command %+v error = %v, want invalid command", command, err)
		}
		stopTestMatchController(t, cancel, runErrors)
	}

	controller, gameEngine, cancel, runErrors := newTestMatchController(t, nil, nil)
	defer stopTestMatchController(t, cancel, runErrors)
	start := make(chan struct{})
	results := make(chan error, 2)
	for index := 0; index < 2; index++ {
		go func() {
			<-start
			_, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep})
			results <- err
		}()
	}
	close(start)
	succeeded, conflicted := 0, 0
	for index := 0; index < 2; index++ {
		err := <-results
		if err == nil {
			succeeded++
		} else if errors.Is(err, ErrInvalidMatchState) {
			conflicted++
		}
	}
	if succeeded != 1 || conflicted != 1 || gameEngine.TickNumber() != 0 {
		t.Fatalf("succeeded=%d conflicted=%d tick=%d", succeeded, conflicted, gameEngine.TickNumber())
	}
}

func TestMatchControllerBuildsConfiguredEngineBeforeStart(t *testing.T) {
	var received []EntitySetup
	factory := func(entities []EntitySetup) (*Engine, error) {
		received = cloneEntitySetups(entities)
		world := testWorld(t)
		return New(world, Config{Logger: log.New(io.Discard, "", 0)})
	}
	controller, err := NewMatchController(factory, 500*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	runErrors := make(chan error, 1)
	go func() { runErrors <- controller.Run(ctx) }()
	defer stopTestMatchController(t, cancel, runErrors)

	configuration := []EntitySetup{
		{ID: 1, Name: "manual", Kind: "human", X: 1, Y: 2, Health: 80, Wisdom: 30, Attack: 9},
		{ID: 2, Name: "bot", Kind: "goblin", X: 3, Y: 4, Health: 40, Wisdom: 10, Attack: 6, Scripts: []string{"heal"}},
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep, Entities: configuration}); err != nil {
		t.Fatal(err)
	}
	if len(received) != 2 || received[0].Name != "manual" || len(received[0].Scripts) != 0 || len(received[1].Scripts) != 1 || received[1].Scripts[0] != "heal" {
		t.Fatalf("factory received %+v", received)
	}
	configuration[0].Name = "changed after command"
	configuration[1].Scripts[0] = "changed"
	if received[0].Name != "manual" {
		t.Fatal("factory retained caller-owned configuration")
	}
	if received[1].Scripts[0] != "heal" {
		t.Fatal("factory retained caller-owned script assignments")
	}
}

func TestMatchControllerValidatesDefaultTickStep(t *testing.T) {
	world := testWorld(t)
	gameEngine, err := New(world, Config{Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []time.Duration{99 * time.Millisecond, 10*time.Second + time.Millisecond, 1500 * time.Microsecond} {
		if _, err := NewMatchController(func([]EntitySetup) (*Engine, error) { return gameEngine, nil }, step, nil); err == nil {
			t.Errorf("default step %s was accepted", step)
		}
	}
}

func TestMatchControllerKeepsCompletedMatchAvailable(t *testing.T) {
	controller, _, cancel, runErrors := newTestMatchController(t, nil, stoppingSystem{})
	defer stopTestMatchController(t, cancel, runErrors)
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep}); err != nil {
		t.Fatal(err)
	}
	state, err := controller.Command(context.Background(), MatchCommand{Action: MatchNext})
	if err != nil || state.Status != MatchCompleted {
		t.Fatalf("completed state=%+v err=%v", state, err)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchNext}); !errors.Is(err, ErrInvalidMatchState) {
		t.Fatalf("command after completion error = %v, want invalid state", err)
	}
}

func TestMatchControllerReturnsManualTickErrorsFromRun(t *testing.T) {
	want := errors.New("simulation failed")
	controller, _, cancel, runErrors := newTestMatchController(t, nil, failingSystem{err: want})
	defer cancel()
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep}); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchNext}); !errors.Is(err, want) {
		t.Fatalf("step error=%v, want %v", err, want)
	}
	select {
	case err := <-runErrors:
		if !errors.Is(err, want) {
			t.Fatalf("run error=%v, want %v", err, want)
		}
	case <-time.After(time.Second):
		t.Fatal("controller did not return the engine error")
	}
}

func TestMatchControllerResetCreatesACleanMatch(t *testing.T) {
	controller, firstEngine, cancel, runErrors := newTestMatchController(t, nil, damageAndStopSystem{})
	defer stopTestMatchController(t, cancel, runErrors)
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchReset}); !errors.Is(err, ErrInvalidMatchState) {
		t.Fatalf("reset while idle error=%v, want invalid state", err)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep}); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Command(context.Background(), MatchCommand{Action: MatchNext}); err != nil {
		t.Fatal(err)
	}
	damaged, _ := firstEngine.Snapshot().Entity(1)
	if damaged.Stats.Health != 40 || controller.State().Status != MatchCompleted {
		t.Fatalf("first match health=%d state=%+v", damaged.Stats.Health, controller.State())
	}

	state, err := controller.Command(context.Background(), MatchCommand{Action: MatchReset})
	if err != nil {
		t.Fatal(err)
	}
	if state.Status != MatchIdle || state.Mode != MatchContinuous || state.TickMS != 500 {
		t.Fatalf("reset state=%+v", state)
	}
	if controller.engine == firstEngine || controller.engine.TickNumber() != 0 {
		t.Fatalf("reset reused engine or tick: same=%v tick=%d", controller.engine == firstEngine, controller.engine.TickNumber())
	}
	clean, _ := controller.engine.Snapshot().Entity(1)
	if clean.Stats.Health != 50 {
		t.Fatalf("reset health=%d, want 50", clean.Stats.Health)
	}
	if state, err := controller.Command(context.Background(), MatchCommand{Action: MatchStart, Mode: MatchStep}); err != nil || state.Status != MatchPaused {
		t.Fatalf("second start state=%+v err=%v", state, err)
	}
}

func newTestMatchController(t *testing.T, clock Clock, system System) (*MatchController, *Engine, context.CancelFunc, <-chan error) {
	t.Helper()
	template := testWorld(t)
	var firstEngine *Engine
	factory := func([]EntitySetup) (*Engine, error) {
		gameEngine, err := New(template.clone(), Config{Clock: clock, Logger: log.New(io.Discard, "", 0)})
		if err != nil {
			return nil, err
		}
		if system != nil {
			gameEngine.AddSystem(system)
		}
		if firstEngine == nil {
			firstEngine = gameEngine
		}
		return gameEngine, nil
	}
	controller, err := NewMatchController(factory, 500*time.Millisecond, &matchStateRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	runErrors := make(chan error, 1)
	go func() { runErrors <- controller.Run(ctx) }()
	return controller, firstEngine, cancel, runErrors
}

func stopTestMatchController(t *testing.T, cancel context.CancelFunc, runErrors <-chan error) {
	t.Helper()
	cancel()
	select {
	case err := <-runErrors:
		if err != nil {
			t.Errorf("controller run: %v", err)
		}
	case <-time.After(time.Second):
		t.Error("controller did not stop after cancellation")
	}
}
