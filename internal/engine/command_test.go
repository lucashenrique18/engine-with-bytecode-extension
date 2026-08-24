package engine

import "testing"

func TestApplyBatchIsAtomic(t *testing.T) {
	world := testWorld(t)

	result, err := world.ApplyBatch([]Command{
		PlaySound(7),
		SetHealth(1, 75),
		SetWisdom(1, 101),
	}, 256)
	if err == nil {
		t.Fatal("expected invalid wisdom to reject the batch")
	}
	if len(result.Events) != 0 || len(result.Effects) != 0 {
		t.Fatalf("rejected batch returned side effects: %+v", result)
	}
	entity, _ := world.Snapshot().Entity(1)
	if entity.Stats.Health != 50 || entity.Stats.Wisdom != 40 {
		t.Fatalf("rejected batch mutated entity: %+v", entity.Stats)
	}
}

func TestDamageEmitsAttackAndDeathAndSetHealthCannotRevive(t *testing.T) {
	world := testWorld(t)
	result, err := world.ApplyBatch([]Command{Damage(2, 1, 90)}, 2)
	if err != nil {
		t.Fatalf("damage: %v", err)
	}
	if len(result.Events) != 2 {
		t.Fatalf("got %d events, want attack and death", len(result.Events))
	}
	if result.Events[0].Kind != EventAttack || result.Events[0].Amount != 50 {
		t.Fatalf("unexpected attack event: %+v", result.Events[0])
	}
	if result.Events[1].Kind != EventDeath || result.Events[1].Source != 2 {
		t.Fatalf("unexpected death event: %+v", result.Events[1])
	}
	dead, _ := world.Snapshot().Entity(1)
	if dead.Alive || dead.Stats.Health != 0 {
		t.Fatalf("entity should be dead: %+v", dead)
	}

	if _, err := world.ApplyBatch([]Command{SetHealth(1, 25)}, 1); err == nil {
		t.Fatal("expected set health to reject revival")
	}
	stillDead, _ := world.Snapshot().Entity(1)
	if stillDead.Alive || stillDead.Stats.Health != 0 {
		t.Fatalf("entity should remain dead: %+v", stillDead)
	}
}

func TestHealClampsHealthAndDoesNotRevive(t *testing.T) {
	world := testWorld(t)
	if _, err := world.ApplyBatch([]Command{Heal(1, 500)}, 0); err != nil {
		t.Fatalf("heal living entity: %v", err)
	}
	entity, _ := world.Snapshot().Entity(1)
	if entity.Stats.Health != entity.Stats.MaxHealth || !entity.Alive {
		t.Fatalf("heal should clamp to max health: %+v", entity)
	}

	if _, err := world.ApplyBatch([]Command{Damage(2, 1, 500)}, 2); err != nil {
		t.Fatalf("lethal damage: %v", err)
	}
	if _, err := world.ApplyBatch([]Command{Heal(1, 25)}, 0); err != nil {
		t.Fatalf("heal dead entity: %v", err)
	}
	entity, _ = world.Snapshot().Entity(1)
	if entity.Alive || entity.Stats.Health != 0 {
		t.Fatalf("heal should not revive: %+v", entity)
	}
}

func TestDeadEntityDoesNotOccupyItsPosition(t *testing.T) {
	world := testWorld(t)
	if _, err := world.ApplyBatch([]Command{Damage(1, 2, 50)}, 2); err != nil {
		t.Fatalf("kill blocker: %v", err)
	}
	if world.Snapshot().PositionOccupied(Vec2{X: 1, Y: 0}, 1) {
		t.Fatal("dead entity should not occupy its position")
	}
	if _, err := world.ApplyBatch([]Command{Move(1, 1, 0)}, 0); err != nil {
		t.Fatalf("move onto dead entity's position: %v", err)
	}
}

func TestApplyBatchHonorsEventBudget(t *testing.T) {
	world := testWorld(t)
	if _, err := world.ApplyBatch([]Command{Damage(2, 1, 5)}, 0); err == nil {
		t.Fatal("expected event budget error")
	}
	entity, _ := world.Snapshot().Entity(1)
	if entity.Stats.Health != 50 {
		t.Fatalf("event budget failure mutated health to %d", entity.Stats.Health)
	}
}

func testWorld(t *testing.T) *World {
	t.Helper()
	world, err := NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	entities := []Entity{
		{ID: 1, Name: "one", Kind: "human", Pos: Vec2{X: 0, Y: 0}, Stats: Stats{Health: 50, MaxHealth: 100, Wisdom: 40, Attack: 10}},
		{ID: 2, Name: "two", Kind: "goblin", Pos: Vec2{X: 1, Y: 0}, Stats: Stats{Health: 50, MaxHealth: 50, Wisdom: 20, Attack: 10}},
	}
	for _, entity := range entities {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	return world
}
