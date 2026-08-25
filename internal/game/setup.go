package game

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"bytecode-example/internal/engine"
)

const (
	Wizard engine.EntityKind = "wizard"
	Goblin engine.EntityKind = "goblin"
	Hobbit engine.EntityKind = "hobbit"
	Dwarf  engine.EntityKind = "dwarf"
	Elf    engine.EntityKind = "elf"
	Human  engine.EntityKind = "human"
)

func NewDemoWorld() (*engine.World, error) {
	return NewConfiguredWorld(DefaultEntitySetups())
}

// DefaultEntitySetups returns a detached copy of the dashboard defaults.
func DefaultEntitySetups() []engine.EntitySetup {
	return []engine.EntitySetup{
		newEntitySetup(1, "Gandalf", Wizard, 0, 0, 120, 100, 18),
		newEntitySetup(2, "Uglúk", Goblin, 11, 11, 55, 25, 12),
		newEntitySetup(3, "Bilbo", Hobbit, 2, 9, 65, 60, 9),
		newEntitySetup(4, "Gimli", Dwarf, 9, 2, 100, 45, 16),
		newEntitySetup(5, "Arwen", Elf, 1, 6, 75, 85, 14),
		newEntitySetup(6, "Aragorn", Human, 6, 1, 85, 55, 13),
	}
}

// NewConfiguredWorld validates editable setup data and creates a fresh world.
func NewConfiguredWorld(setups []engine.EntitySetup) (*engine.World, error) {
	if len(setups) < 2 {
		return nil, fmt.Errorf("at least two entities are required")
	}
	if len(setups) > 32 {
		return nil, fmt.Errorf("at most 32 entities are allowed")
	}
	world, err := engine.NewWorld(12, 12)
	if err != nil {
		return nil, err
	}
	for _, setup := range setups {
		name := strings.TrimSpace(setup.Name)
		if name == "" || utf8.RuneCountInString(name) > 40 {
			return nil, fmt.Errorf("entity %d name must contain 1 to 40 characters", setup.ID)
		}
		if !knownKind(setup.Kind) {
			return nil, fmt.Errorf("entity %d has unsupported kind %q", setup.ID, setup.Kind)
		}
		scripts, err := normalizeScripts(setup.ID, setup.Scripts)
		if err != nil {
			return nil, err
		}
		entity := engine.Entity{
			ID: setup.ID, Name: name, Kind: setup.Kind, Pos: engine.Vec2{X: setup.X, Y: setup.Y},
			Stats: engine.Stats{Health: setup.Health, MaxHealth: setup.Health, Wisdom: setup.Wisdom, Attack: setup.Attack},
			Alive: true, Scripts: scripts,
		}
		if err := world.AddEntity(entity); err != nil {
			return nil, err
		}
	}
	return world, nil
}

func newEntitySetup(id engine.EntityID, name string, kind engine.EntityKind, x, y, health, wisdom, attack int32) engine.EntitySetup {
	return engine.EntitySetup{ID: id, Name: name, Kind: kind, X: x, Y: y, Health: health, Wisdom: wisdom, Attack: attack, Scripts: make([]string, 0)}
}

func normalizeScripts(id engine.EntityID, scripts []string) ([]string, error) {
	if len(scripts) > 128 {
		return nil, fmt.Errorf("entity %d has too many scripts", id)
	}
	normalized := make([]string, 0, len(scripts))
	seen := make(map[string]struct{}, len(scripts))
	for _, script := range scripts {
		script = strings.TrimSpace(script)
		if script == "" || utf8.RuneCountInString(script) > 128 {
			return nil, fmt.Errorf("entity %d has an invalid script name", id)
		}
		if _, duplicate := seen[script]; duplicate {
			return nil, fmt.Errorf("entity %d assigns script %q more than once", id, script)
		}
		seen[script] = struct{}{}
		normalized = append(normalized, script)
	}
	return normalized, nil
}

func knownKind(kind engine.EntityKind) bool {
	switch kind {
	case Wizard, Goblin, Hobbit, Dwarf, Elf, Human:
		return true
	default:
		return false
	}
}

func newEntity(id engine.EntityID, name string, kind engine.EntityKind, x, y, health, wisdom, attack int32) engine.Entity {
	return engine.Entity{
		ID: id, Name: name, Kind: kind, Pos: engine.Vec2{X: x, Y: y},
		Stats: engine.Stats{Health: health, MaxHealth: health, Wisdom: wisdom, Attack: attack},
		Alive: true,
	}
}
