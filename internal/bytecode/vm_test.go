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
		PushInt(5),
		Heal(),
	)
	if err != nil {
		t.Fatal(err)
	}
	event := engine.Event{Kind: engine.EventAttack, Source: 2, Target: 1, Amount: 10}
	commands, err := NewVM().Execute(program, world.Snapshot(), &event)
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 1 || commands[0].Kind != engine.CommandHeal || commands[0].Value != 5 {
		t.Fatalf("unexpected commands: %+v", commands)
	}
}

func TestVMSelfUsesOwningEntityContext(t *testing.T) {
	world := bytecodeTestWorld(t)
	program, err := NewProgram("self-heal", StartTrigger(), Self(), PushInt(5), Heal())
	if err != nil {
		t.Fatal(err)
	}
	commands, trace, err := NewVM().ExecuteTracedForEntity(program, world.Snapshot(), 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if trace.EntityID != 1 || len(commands) != 1 || commands[0].EntityID != 1 || commands[0].Kind != engine.CommandHeal {
		t.Fatalf("self execution commands=%+v trace=%+v", commands, trace)
	}
	if _, err := NewVM().Execute(program, world.Snapshot(), nil); err == nil || !strings.Contains(err.Error(), "entity context") {
		t.Fatalf("self without owner error=%v", err)
	}
}

func TestVMTraceAndDisassemblyExposeStackTransitions(t *testing.T) {
	world := bytecodeTestWorld(t)
	program, err := NewProgram("trace", StartTrigger(),
		PushInt(50), PushInt(50), Add(), PlaySound(),
	)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := program.Disassemble()
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 5 || decoded[2].Opcode != "add" || decoded[2].Offset != 10 || decoded[4].Opcode != "halt" {
		t.Fatalf("unexpected disassembly: %+v", decoded)
	}

	commands, trace, err := NewVM().ExecuteTraced(program, world.Snapshot(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !trace.Success || len(trace.Steps) != 5 || len(commands) != 1 {
		t.Fatalf("unexpected trace summary: %+v", trace)
	}
	add := trace.Steps[2]
	if got := add.StackBefore; len(got) != 2 || got[0] != 50 || got[1] != 50 {
		t.Fatalf("add stack before = %v", got)
	}
	if got := add.StackAfter; len(got) != 1 || got[0] != 100 {
		t.Fatalf("add stack after = %v", got)
	}
	play := trace.Steps[3]
	if len(play.StackAfter) != 0 || len(play.EmittedCommands) != 1 || play.EmittedCommands[0].Kind != engine.CommandPlaySound {
		t.Fatalf("unexpected play_sound trace: %+v", play)
	}
}

func TestVMTracePreservesFailureState(t *testing.T) {
	world := bytecodeTestWorld(t)
	program := &Program{Name: "underflow", Trigger: StartTrigger(), code: []byte{byte(OpAdd), byte(OpHalt)}}
	commands, trace, err := NewVM().ExecuteTraced(program, world.Snapshot(), nil)
	if err == nil || commands != nil {
		t.Fatalf("got commands=%v err=%v, want failure", commands, err)
	}
	if trace.Success || len(trace.Steps) != 1 || trace.Steps[0].Opcode != "add" || !strings.Contains(trace.Steps[0].Error, "underflow") {
		t.Fatalf("unexpected failure trace: %+v", trace)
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

func bytecodeTestWorld(t *testing.T, scripts ...string) *engine.World {
	t.Helper()
	world, err := engine.NewWorld(5, 5)
	if err != nil {
		t.Fatal(err)
	}
	entities := []engine.Entity{
		{ID: 1, Name: "wizard", Kind: "wizard", Pos: engine.Vec2{}, Stats: engine.Stats{Health: 45, MaxHealth: 120, Wisdom: 80, Attack: 10}, Scripts: append([]string(nil), scripts...)},
		{ID: 2, Name: "goblin", Kind: "goblin", Pos: engine.Vec2{X: 1}, Stats: engine.Stats{Health: 50, MaxHealth: 50, Wisdom: 20, Attack: 10}},
	}
	for _, entity := range entities {
		if err := world.AddEntity(entity); err != nil {
			t.Fatal(err)
		}
	}
	return world
}
