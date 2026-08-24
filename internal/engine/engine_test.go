package engine

import (
	"context"
	"io"
	"log"
	"testing"
	"time"
)

type eventRecorder struct {
	events []Event
}

func (recorder *eventRecorder) OnStart(ctx *Context) {
	if err := ctx.Apply([]Command{Damage(2, 1, 5)}); err != nil {
		panic(err)
	}
}
func (*eventRecorder) OnTick(*Context, uint64) {}
func (recorder *eventRecorder) OnEvent(_ *Context, event Event) {
	recorder.events = append(recorder.events, event)
}

func TestEventsAreDeferredUntilNextTick(t *testing.T) {
	world := testWorld(t)
	gameEngine, err := New(world, Config{Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	recorder := &eventRecorder{}
	gameEngine.AddExtension(recorder)

	gameEngine.Start()
	if len(recorder.events) != 0 {
		t.Fatal("start event was processed in the same phase")
	}
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	if len(recorder.events) != 1 || recorder.events[0].Kind != EventAttack {
		t.Fatalf("unexpected deferred events: %+v", recorder.events)
	}
}

type blockedClock struct{ ticker *blockedTicker }
type blockedTicker struct{ channel chan time.Time }

func (clock blockedClock) NewTicker(time.Duration) Ticker { return clock.ticker }
func (ticker *blockedTicker) C() <-chan time.Time         { return ticker.channel }
func (*blockedTicker) Stop()                              {}

func TestRunStopsOnContextCancellation(t *testing.T) {
	world := testWorld(t)
	ticker := &blockedTicker{channel: make(chan time.Time)}
	gameEngine, err := New(world, Config{
		Clock: blockedClock{ticker: ticker}, Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := gameEngine.Run(ctx); err != nil {
		t.Fatalf("run: %v", err)
	}
	if gameEngine.TickNumber() != 0 {
		t.Fatalf("got tick %d, want 0", gameEngine.TickNumber())
	}
}

type stoppingSystem struct{}

func (stoppingSystem) Update(ctx *Context, _ uint64) error {
	ctx.Stop()
	return nil
}

func TestRunStopsWhenSimulationCompletes(t *testing.T) {
	world := testWorld(t)
	ticker := &blockedTicker{channel: make(chan time.Time, 1)}
	ticker.channel <- time.Now()
	gameEngine, err := New(world, Config{
		Clock: blockedClock{ticker: ticker}, Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddSystem(stoppingSystem{})

	if err := gameEngine.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if !gameEngine.Stopped() || gameEngine.TickNumber() != 1 {
		t.Fatalf("got stopped=%v tick=%d, want stopped at tick 1", gameEngine.Stopped(), gameEngine.TickNumber())
	}
}
