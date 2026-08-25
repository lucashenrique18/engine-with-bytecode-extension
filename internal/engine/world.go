package engine

import (
	"fmt"
	"sort"
)

// EntityID is a stable identifier that can safely be referenced by scripts.
type EntityID int32

// EntityKind identifies the kind of a game object without requiring a
// different Go type for every race.
type EntityKind string

// Vec2 is a position on the integer game grid.
type Vec2 struct {
	X int32
	Y int32
}

// Stats contains the attributes exposed to the game and to bytecode scripts.
type Stats struct {
	Health    int32
	MaxHealth int32
	Wisdom    int32
	Attack    int32
}

// Entity is one object in the game world.
type Entity struct {
	ID      EntityID
	Name    string
	Kind    EntityKind
	Pos     Vec2
	Stats   Stats
	Alive   bool
	Scripts []string
}

// World owns mutable game state. Mutations are intentionally kept inside the
// engine package and are performed through command batches.
type World struct {
	width    int32
	height   int32
	entities map[EntityID]*Entity
}

// NewWorld creates an empty grid world.
func NewWorld(width, height int32) (*World, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("world dimensions must be positive")
	}
	return &World{
		width:    width,
		height:   height,
		entities: make(map[EntityID]*Entity),
	}, nil
}

// AddEntity adds initial state before the engine starts. Subsequent changes
// should use commands so they remain validated and transactional.
func (w *World) AddEntity(entity Entity) error {
	if entity.ID <= 0 {
		return fmt.Errorf("entity ID must be positive")
	}
	if _, exists := w.entities[entity.ID]; exists {
		return fmt.Errorf("entity ID %d already exists", entity.ID)
	}
	if entity.Name == "" {
		return fmt.Errorf("entity %d must have a name", entity.ID)
	}
	if !w.inBounds(entity.Pos) {
		return fmt.Errorf("entity %d position (%d,%d) is outside the world", entity.ID, entity.Pos.X, entity.Pos.Y)
	}
	if w.positionOccupied(entity.Pos, 0) {
		return fmt.Errorf("entity %d position (%d,%d) is occupied", entity.ID, entity.Pos.X, entity.Pos.Y)
	}
	if entity.Stats.MaxHealth <= 0 {
		return fmt.Errorf("entity %d max health must be positive", entity.ID)
	}
	if entity.Stats.Health < 0 || entity.Stats.Health > entity.Stats.MaxHealth {
		return fmt.Errorf("entity %d health must be between 0 and %d", entity.ID, entity.Stats.MaxHealth)
	}
	if entity.Stats.Wisdom < 0 || entity.Stats.Wisdom > 100 {
		return fmt.Errorf("entity %d wisdom must be between 0 and 100", entity.ID)
	}
	if entity.Stats.Attack < 0 {
		return fmt.Errorf("entity %d attack cannot be negative", entity.ID)
	}
	entity.Alive = entity.Stats.Health > 0
	copy := cloneEntity(entity)
	w.entities[entity.ID] = &copy
	return nil
}

func (w *World) clone() *World {
	clone := &World{
		width:    w.width,
		height:   w.height,
		entities: make(map[EntityID]*Entity, len(w.entities)),
	}
	for id, entity := range w.entities {
		copy := cloneEntity(*entity)
		clone.entities[id] = &copy
	}
	return clone
}

func (w *World) inBounds(pos Vec2) bool {
	return pos.X >= 0 && pos.Y >= 0 && pos.X < w.width && pos.Y < w.height
}

func (w *World) positionOccupied(pos Vec2, except EntityID) bool {
	for id, entity := range w.entities {
		if id != except && entity.Alive && entity.Pos == pos {
			return true
		}
	}
	return false
}

// Snapshot is a detached, read-only-by-convention view of the world. Its
// methods only return entity values, never pointers into mutable state.
type Snapshot struct {
	width    int32
	height   int32
	entities map[EntityID]Entity
}

// Snapshot returns a deep copy suitable for systems and extensions.
func (w *World) Snapshot() Snapshot {
	entities := make(map[EntityID]Entity, len(w.entities))
	for id, entity := range w.entities {
		entities[id] = cloneEntity(*entity)
	}
	return Snapshot{width: w.width, height: w.height, entities: entities}
}

// Width returns the grid width.
func (s Snapshot) Width() int32 { return s.width }

// Height returns the grid height.
func (s Snapshot) Height() int32 { return s.height }

// InBounds reports whether a position belongs to the grid.
func (s Snapshot) InBounds(pos Vec2) bool {
	return pos.X >= 0 && pos.Y >= 0 && pos.X < s.width && pos.Y < s.height
}

// Entity returns one detached entity value.
func (s Snapshot) Entity(id EntityID) (Entity, bool) {
	entity, ok := s.entities[id]
	return cloneEntity(entity), ok
}

// PositionOccupied reports whether a living entity occupies pos.
func (s Snapshot) PositionOccupied(pos Vec2, except EntityID) bool {
	for id, entity := range s.entities {
		if id != except && entity.Alive && entity.Pos == pos {
			return true
		}
	}
	return false
}

// Entities returns all entities ordered by stable ID.
func (s Snapshot) Entities() []Entity {
	entities := make([]Entity, 0, len(s.entities))
	for _, entity := range s.entities {
		entities = append(entities, cloneEntity(entity))
	}
	sort.Slice(entities, func(i, j int) bool { return entities[i].ID < entities[j].ID })
	return entities
}

func cloneEntity(entity Entity) Entity {
	entity.Scripts = append([]string(nil), entity.Scripts...)
	return entity
}
