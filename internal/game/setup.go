package game

import "bytecode-example/internal/engine"

const (
	Wizard engine.EntityKind = "wizard"
	Goblin engine.EntityKind = "goblin"
	Hobbit engine.EntityKind = "hobbit"
	Dwarf  engine.EntityKind = "dwarf"
	Elf    engine.EntityKind = "elf"
	Human  engine.EntityKind = "human"
)

func NewDemoWorld() (*engine.World, error) {
	world, err := engine.NewWorld(12, 12)
	if err != nil {
		return nil, err
	}

	entities := []engine.Entity{
		newEntity(1, "Gandalf", Wizard, 0, 0, 120, 100, 18),
		newEntity(2, "Uglúk", Goblin, 11, 11, 55, 25, 12),
		newEntity(3, "Bilbo", Hobbit, 2, 9, 65, 60, 9),
		newEntity(4, "Gimli", Dwarf, 9, 2, 100, 45, 16),
		newEntity(5, "Arwen", Elf, 1, 6, 75, 85, 14),
		newEntity(6, "Aragorn", Human, 6, 1, 85, 55, 13),
	}
	for _, entity := range entities {
		if err := world.AddEntity(entity); err != nil {
			return nil, err
		}
	}
	return world, nil
}

func newEntity(id engine.EntityID, name string, kind engine.EntityKind, x, y, health, wisdom, attack int32) engine.Entity {
	return engine.Entity{
		ID: id, Name: name, Kind: kind, Pos: engine.Vec2{X: x, Y: y},
		Stats: engine.Stats{Health: health, MaxHealth: health, Wisdom: wisdom, Attack: attack},
		Alive: true,
	}
}
