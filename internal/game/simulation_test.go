package game

import (
	"bytes"
	"io"
	"log"
	"path/filepath"
	"testing"

	"bytecode-example/internal/bytecode"
	"bytecode-example/internal/engine"
)

func TestNearestTargetUsesLowestIDAsTieBreaker(t *testing.T) {
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	entities := []engine.Entity{
		newEntity(3, "actor", Human, 2, 2, 20, 20, 5),
		newEntity(2, "lower", Elf, 0, 2, 20, 20, 5),
		newEntity(4, "higher", Goblin, 4, 2, 20, 20, 5),
	}
	for _, entity := range entities {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	actor, _ := world.Snapshot().Entity(3)
	target, ok := nearestTarget(world.Snapshot(), actor)
	if !ok || target.ID != 2 {
		t.Fatalf("got target %+v, want ID 2", target)
	}
}

func TestSimulationAttacksAdjacentEntity(t *testing.T) {
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, entity := range []engine.Entity{
		newEntity(1, "attacker", Human, 0, 0, 30, 20, 7),
		newEntity(2, "target", Goblin, 1, 0, 30, 20, 4),
	} {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	gameEngine, err := engine.New(world, engine.Config{Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddSystem(NewSimulation())
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	one, _ := gameEngine.Snapshot().Entity(1)
	two, _ := gameEngine.Snapshot().Entity(2)
	if one.Stats.Health != 26 || two.Stats.Health != 23 {
		t.Fatalf("unexpected health after ordered attacks: one=%d two=%d", one.Stats.Health, two.Stats.Health)
	}
	if gameEngine.Stopped() {
		t.Fatal("engine stopped while multiple entities were alive")
	}
}

func TestConfiguredWorldValidatesAndPreservesScriptAssignments(t *testing.T) {
	setups := DefaultEntitySetups()[:2]
	setups[0].Scripts = []string{"startup", "heal"}
	setups[0].Health = 77
	world, err := NewConfiguredWorld(setups)
	if err != nil {
		t.Fatal(err)
	}
	entity, _ := world.Snapshot().Entity(setups[0].ID)
	if len(entity.Scripts) != 2 || entity.Scripts[0] != "startup" || entity.Stats.Health != 77 || entity.Stats.MaxHealth != 77 {
		t.Fatalf("configured entity = %+v", entity)
	}

	setups[1].X, setups[1].Y = setups[0].X, setups[0].Y
	if _, err := NewConfiguredWorld(setups); err == nil {
		t.Fatal("occupied starting position was accepted")
	}
}

func TestConfiguredWorldEnforcesEntityCount(t *testing.T) {
	defaults := DefaultEntitySetups()
	if _, err := NewConfiguredWorld(defaults[:1]); err == nil {
		t.Fatal("single-entity world was accepted")
	}
	tooMany := make([]engine.EntitySetup, 33)
	for index := range tooMany {
		tooMany[index] = newEntitySetup(engine.EntityID(index+1), "fighter", Human, int32(index%12), int32(index/12), 10, 10, 1)
	}
	if _, err := NewConfiguredWorld(tooMany); err == nil {
		t.Fatal("33-entity world was accepted")
	}
}

func TestSimulationStopsWhenOneLivingEntityRemains(t *testing.T) {
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, entity := range []engine.Entity{
		newEntity(1, "winner", Human, 0, 0, 30, 20, 10),
		newEntity(2, "target", Goblin, 1, 0, 10, 20, 4),
	} {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	gameEngine, err := engine.New(world, engine.Config{Logger: log.New(&output, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddSystem(NewSimulation())

	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	if !gameEngine.Stopped() {
		t.Fatal("engine did not stop after finding the winner")
	}
	if got := output.String(); got != "[Combat] winner attacks target for 10\n[Game] winner wins\n" {
		t.Fatalf("unexpected output %q", got)
	}

	decisiveTick := gameEngine.TickNumber()
	if err := gameEngine.Tick(); err != nil {
		t.Fatal(err)
	}
	if gameEngine.TickNumber() != decisiveTick {
		t.Fatalf("tick advanced after winner from %d to %d", decisiveTick, gameEngine.TickNumber())
	}
}

func TestNextMoveFallsBackToYAxisWhenXIsOccupied(t *testing.T) {
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	for _, entity := range []engine.Entity{
		newEntity(1, "actor", Human, 0, 0, 20, 20, 5),
		newEntity(2, "target", Goblin, 2, 2, 20, 20, 5),
		newEntity(3, "blocker", Elf, 1, 0, 20, 20, 5),
	} {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := world.Snapshot()
	actor, _ := snapshot.Entity(1)
	target, _ := snapshot.Entity(2)
	delta, ok := nextMove(snapshot, actor, target)
	if !ok || delta != (engine.Vec2{Y: 1}) {
		t.Fatalf("got delta %+v, ok=%v", delta, ok)
	}
}

func TestDemoSimulationWithScriptsReachesOneWinner(t *testing.T) {
	programs, issues := bytecode.LoadDirectory(filepath.Join("..", "..", "scripts"))
	if len(issues) != 0 {
		t.Fatalf("load scripts: %v", issues)
	}
	setups := DefaultEntitySetups()
	bytecode.AssignDefaultPrograms(setups, programs)
	world, err := NewConfiguredWorld(setups)
	if err != nil {
		t.Fatal(err)
	}
	gameEngine, err := engine.New(world, engine.Config{Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	gameEngine.AddExtension(bytecode.NewRuntime(programs, log.New(io.Discard, "", 0)))
	gameEngine.AddSystem(NewSimulation())

	for range 30 {
		if err := gameEngine.Tick(); err != nil {
			t.Fatal(err)
		}
	}

	alive := make([]engine.Entity, 0, 1)
	for _, entity := range gameEngine.Snapshot().Entities() {
		if entity.Alive {
			alive = append(alive, entity)
		}
	}
	if len(alive) != 1 || alive[0].Name != "Gandalf" {
		t.Fatalf("got living entities %+v, want Gandalf as the sole winner", alive)
	}
	if !gameEngine.Stopped() {
		t.Fatal("engine did not stop after Gandalf won")
	}
}
