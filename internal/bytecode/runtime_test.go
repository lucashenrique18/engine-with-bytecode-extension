package bytecode

import (
	"bytes"
	"log"
	"path/filepath"
	"testing"

	"bytecode-example/internal/engine"
)

type damageOnceSystem struct{ done bool }

type executionRecorder struct {
	traces []ExecutionTrace
}

func (recorder *executionRecorder) ObserveExecution(trace ExecutionTrace) {
	recorder.traces = append(recorder.traces, trace)
}

func (system *damageOnceSystem) Update(ctx *engine.Context, _ uint64) error {
	if system.done {
		return nil
	}
	system.done = true
	return ctx.Apply([]engine.Command{engine.Damage(2, 1, 10)})
}

func TestRuntimeSchedulesStartIntervalAndDeferredEvent(t *testing.T) {
	world := bytecodeTestWorld(t)
	start, err := NewProgram("start", StartTrigger(),
		PushEntity(1), PushInt(20), SetAttack(),
	)
	if err != nil {
		t.Fatal(err)
	}
	interval, err := NewProgram("interval", IntervalTrigger(2),
		PushEntity(1), PushInt(70), SetWisdom(),
	)
	if err != nil {
		t.Fatal(err)
	}
	heal, err := NewProgram("heal", EventTrigger(engine.EventAttack),
		EventTarget(), PushInt(5), Heal(),
	)
	if err != nil {
		t.Fatal(err)
	}

	gameEngine, err := engine.New(world, engine.Config{Logger: log.New(&bytes.Buffer{}, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(NewRuntime([]*Program{start, interval, heal}, nil))
	gameEngine.AddSystem(&damageOnceSystem{})

	gameEngine.Start()
	entity, _ := gameEngine.Snapshot().Entity(1)
	if entity.Stats.Attack != 20 {
		t.Fatalf("start trigger did not run: attack=%d", entity.Stats.Attack)
	}
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	entity, _ = gameEngine.Snapshot().Entity(1)
	if entity.Stats.Health != 35 || entity.Stats.Wisdom != 80 {
		t.Fatalf("unexpected state after tick 1: %+v", entity.Stats)
	}
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	entity, _ = gameEngine.Snapshot().Entity(1)
	if entity.Stats.Health != 40 || entity.Stats.Wisdom != 70 {
		t.Fatalf("event or interval trigger did not run on tick 2: %+v", entity.Stats)
	}
}

func TestRuntimeDisablesOnlyFailingScript(t *testing.T) {
	world := bytecodeTestWorld(t)
	bad, err := NewProgram("bad", StartTrigger(),
		PushEntity(1), PushInt(999), SetHealth(),
	)
	if err != nil {
		t.Fatal(err)
	}
	good, err := NewProgram("good", StartTrigger(),
		PushEntity(1), PushInt(60), SetWisdom(),
	)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := log.New(&logs, "", 0)
	recorder := &executionRecorder{}
	runtime := NewRuntime([]*Program{bad, good}, logger, recorder)
	gameEngine, err := engine.New(world, engine.Config{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(runtime)
	gameEngine.Start()

	entity, _ := gameEngine.Snapshot().Entity(1)
	if entity.Stats.Health != 45 || entity.Stats.Wisdom != 60 {
		t.Fatalf("failure isolation produced wrong state: %+v", entity.Stats)
	}
	if !runtime.Disabled("bad") || runtime.Disabled("good") {
		t.Fatalf("unexpected disabled states: bad=%v good=%v", runtime.Disabled("bad"), runtime.Disabled("good"))
	}
	if !bytes.Contains(logs.Bytes(), []byte("program \"bad\" disabled")) {
		t.Fatalf("missing failure log: %s", logs.String())
	}
	if len(recorder.traces) != 2 {
		t.Fatalf("got %d execution traces, want 2", len(recorder.traces))
	}
	if recorder.traces[0].Applied || !recorder.traces[0].Disabled || recorder.traces[0].Error == "" {
		t.Fatalf("unexpected failed execution trace: %+v", recorder.traces[0])
	}
	if !recorder.traces[1].Success || !recorder.traces[1].Applied || recorder.traces[1].Disabled {
		t.Fatalf("unexpected successful execution trace: %+v", recorder.traces[1])
	}
}

func TestExampleScriptsIntegrateWithEngine(t *testing.T) {
	world := bytecodeTestWorld(t)
	programs, issues := LoadDirectory(filepath.Join("..", "..", "scripts"))
	if len(issues) != 0 {
		t.Fatalf("load scripts: %v", issues)
	}
	gameEngine, err := engine.New(world, engine.Config{Logger: log.New(&bytes.Buffer{}, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(NewRuntime(programs, nil))
	gameEngine.AddSystem(&damageOnceSystem{})

	gameEngine.Start()
	entity, _ := gameEngine.Snapshot().Entity(1)
	if entity.Stats.Health != 100 {
		t.Fatalf("startup script set health to %d, want 100", entity.Stats.Health)
	}
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	entity, _ = gameEngine.Snapshot().Entity(1)
	if entity.Stats.Health != 95 {
		t.Fatalf("event script set health to %d, want 95", entity.Stats.Health)
	}
}
