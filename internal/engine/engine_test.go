package engine

import (
	"context"
	"io"
	"log"
	"reflect"
	"testing"
	"time"
)

type observationRecorder struct {
	observations []Observation
}

func (recorder *observationRecorder) Observe(observation Observation) {
	recorder.observations = append(recorder.observations, observation)
}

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

func TestObserverReportsOrderedDetachedDiagnostics(t *testing.T) {
	world := testWorld(t)
	recorder := &observationRecorder{}
	gameEngine, err := New(world, Config{
		Observer: recorder, Logger: log.New(io.Discard, "", 0),
	})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(&eventRecorder{})

	gameEngine.Start()
	wantStart := []ObservationKind{
		ObservationPhaseChanged,
		ObservationBatchCommitted,
		ObservationPhaseChanged,
		ObservationRenderCompleted,
	}
	if got := observationKinds(recorder.observations); !reflect.DeepEqual(got, wantStart) {
		t.Fatalf("start observations = %v, want %v", got, wantStart)
	}
	batch := recorder.observations[1]
	if batch.Phase != PhaseStartup || len(batch.Commands) != 1 || len(batch.Events) != 1 {
		t.Fatalf("unexpected startup batch: %+v", batch)
	}
	batch.Commands[0].Value = 999
	batch.Events[0].Amount = 999

	recorder.observations = nil
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	wantTick := []ObservationKind{
		ObservationPhaseChanged,
		ObservationEventDispatched,
		ObservationPhaseChanged,
		ObservationPhaseChanged,
		ObservationPhaseChanged,
		ObservationRenderCompleted,
	}
	if got := observationKinds(recorder.observations); !reflect.DeepEqual(got, wantTick) {
		t.Fatalf("tick observations = %v, want %v", got, wantTick)
	}
	if dispatched := recorder.observations[1]; dispatched.Tick != 1 || dispatched.Phase != PhasePreviousEvents || dispatched.Event.Amount != 5 {
		t.Fatalf("unexpected dispatched event: %+v", dispatched)
	}
}

func observationKinds(observations []Observation) []ObservationKind {
	kinds := make([]ObservationKind, len(observations))
	for index, observation := range observations {
		kinds[index] = observation.Kind
	}
	return kinds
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
	recorder := &observationRecorder{}
	gameEngine, err := New(world, Config{
		Clock: blockedClock{ticker: ticker}, Observer: recorder, Logger: log.New(io.Discard, "", 0),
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
	stopped := false
	for _, observation := range recorder.observations {
		if observation.Kind == ObservationEngineStopped && observation.Phase == PhaseSimulation {
			stopped = true
		}
	}
	if !stopped {
		t.Fatal("observer did not receive engine completion")
	}
}
