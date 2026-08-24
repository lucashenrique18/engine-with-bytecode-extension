package bytecode

import (
	"encoding/binary"
	"strings"
	"testing"

	"bytecode-example/internal/engine"
)

func TestVMExecutesOriginalArithmeticSpell(t *testing.T) {
	world := bytecodeTestWorld(t)
	program, err := NewProgram("original", StartTrigger(),
		PushInt(1),
		PlaySound(),
		PushEntity(1),
		PushInt(50),
		PushInt(50),
		Add(),
		SetHealth(),
	)
	if err != nil {
		t.Fatal(err)
	}
	commands, err := NewVM().Execute(program, world.Snapshot(), nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	result, err := world.ApplyBatch(commands, 256)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	entity, _ := world.Snapshot().Entity(1)
	if entity.Stats.Health != 100 {
		t.Fatalf("got health %d, want 100", entity.Stats.Health)
	}
	if len(result.Effects) != 1 || result.Effects[0].Kind != engine.EffectSound {
		t.Fatalf("unexpected effects: %+v", result.Effects)
	}
}

func TestVMReadsEventData(t *testing.T) {
	world := bytecodeTestWorld(t)
	program, err := NewProgram("heal", EventTrigger(engine.EventAttack),
		EventTarget(),
		EventTarget(),
		GetHealth(),
		PushInt(5),
		Add(),
		SetHealth(),
	)
	if err != nil {
		t.Fatal(err)
	}
	event := engine.Event{Kind: engine.EventAttack, Source: 2, Target: 1, Amount: 10}
	commands, err := NewVM().Execute(program, world.Snapshot(), &event)
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 1 || commands[0].Kind != engine.CommandSetHealth || commands[0].Value != 50 {
		t.Fatalf("unexpected commands: %+v", commands)
	}
}

func TestVMRejectsMalformedBytecode(t *testing.T) {
	world := bytecodeTestWorld(t)
	tests := map[string][]byte{
		"truncated operand": {byte(OpPushInt), 1},
		"unknown opcode":    {255},
		"underflow":         {byte(OpAdd), byte(OpHalt)},
		"no halt":           {byte(OpPushInt), 0, 0, 0, 0, byte(OpPlaySound)},
	}
	for name, code := range tests {
		t.Run(name, func(t *testing.T) {
			program := &Program{Name: name, Trigger: StartTrigger(), code: code}
			if _, err := NewVM().Execute(program, world.Snapshot(), nil); err == nil {
				t.Fatal("expected VM error")
			}
		})
	}
}

func TestVMProtectsStackAndExecutionLimits(t *testing.T) {
	world := bytecodeTestWorld(t)
	push := func(code []byte, value int32) []byte {
		code = append(code, byte(OpPushInt))
		var encoded [4]byte
		binary.LittleEndian.PutUint32(encoded[:], uint32(value))
		return append(code, encoded[:]...)
	}

	var overflow []byte
	for range stackCapacity + 1 {
		overflow = push(overflow, 1)
	}
	overflow = append(overflow, byte(OpHalt))
	program := &Program{Name: "overflow", Trigger: StartTrigger(), code: overflow}
	if _, err := NewVM().Execute(program, world.Snapshot(), nil); err == nil || !strings.Contains(err.Error(), "stack overflow") {
		t.Fatalf("got %v, want stack overflow", err)
	}

	var tooMany []byte
	for range maxExecutionSteps / 2 {
		tooMany = push(tooMany, 1)
		tooMany = append(tooMany, byte(OpPlaySound))
	}
	tooMany = append(tooMany, byte(OpHalt))
	program = &Program{Name: "steps", Trigger: StartTrigger(), code: tooMany}
	if _, err := NewVM().Execute(program, world.Snapshot(), nil); err == nil || !strings.Contains(err.Error(), "step limit") {
		t.Fatalf("got %v, want step limit", err)
	}
}

func bytecodeTestWorld(t *testing.T) *engine.World {
	t.Helper()
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	entities := []engine.Entity{
		{ID: 1, Name: "wizard", Kind: "wizard", Pos: engine.Vec2{}, Stats: engine.Stats{Health: 45, MaxHealth: 120, Wisdom: 80, Attack: 10}},
		{ID: 2, Name: "goblin", Kind: "goblin", Pos: engine.Vec2{X: 1}, Stats: engine.Stats{Health: 50, MaxHealth: 50, Wisdom: 20, Attack: 10}},
	}
	for _, entity := range entities {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	return world
}
