package bytecode

import (
	"path/filepath"
	"strings"
	"testing"

	"bytecode-example/internal/engine"
)

func TestCompileJSONBuildsProgramAndAddsHalt(t *testing.T) {
	source := `{
		"version": 1,
		"name": "spell",
		"trigger": {"kind": "start"},
		"instructions": [
			{"op": "push_entity", "value": 1},
			{"op": "push_int", "value": 50},
			{"op": "push_int", "value": 50},
			{"op": "add"},
			{"op": "set_health"}
		]
	}`
	program, err := CompileJSON(strings.NewReader(source))
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	code := program.Bytecode()
	if program.Name != "spell" || program.Trigger.Kind != TriggerStart {
		t.Fatalf("unexpected program: %+v", program)
	}
	if len(code) == 0 || Opcode(code[len(code)-1]) != OpHalt {
		t.Fatalf("compiler did not append halt: %v", code)
	}
}

func TestCompileJSONRejectsInvalidPrograms(t *testing.T) {
	tests := map[string]string{
		"version":               `{"version":2,"name":"x","trigger":{"kind":"start"},"instructions":[]}`,
		"unknown opcode":        `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"explode"}]}`,
		"missing operand":       `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"push_int"}]}`,
		"extra operand":         `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"halt","value":1}]}`,
		"stack underflow":       `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"add"}]}`,
		"stack leftover":        `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"push_int","value":1}]}`,
		"event outside trigger": `{"version":1,"name":"x","trigger":{"kind":"start"},"instructions":[{"op":"event_target"},{"op":"play_sound"}]}`,
		"zero interval":         `{"version":1,"name":"x","trigger":{"kind":"interval","every_ticks":0},"instructions":[]}`,
		"unknown field":         `{"version":1,"name":"x","extra":true,"trigger":{"kind":"start"},"instructions":[]}`,
	}
	for name, source := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := CompileJSON(strings.NewReader(source)); err == nil {
				t.Fatal("expected compilation error")
			}
		})
	}
}

func TestTypedAssemblerValidatesTriggerAndStack(t *testing.T) {
	if _, err := NewProgram("event", EventTrigger(engine.EventAttack),
		EventTarget(), PlaySound(),
	); err != nil {
		t.Fatalf("valid event program: %v", err)
	}
	if _, err := NewProgram("bad", StartTrigger(), Add()); err == nil {
		t.Fatal("expected assembler stack error")
	}
}

func TestTypedAssemblerRejectsStackOverflow(t *testing.T) {
	instructions := make([]Instruction, 0, stackCapacity*2)
	for range stackCapacity + 1 {
		instructions = append(instructions, PushInt(1))
	}
	for range stackCapacity + 1 {
		instructions = append(instructions, PlaySound())
	}
	if _, err := NewProgram("overflow", StartTrigger(), instructions...); err == nil {
		t.Fatal("expected stack capacity error")
	}
}

func TestLoadExampleScripts(t *testing.T) {
	programs, issues := LoadDirectory(filepath.Join("..", "..", "scripts"))
	if len(issues) != 0 {
		t.Fatalf("load example scripts: %v", issues)
	}
	if len(programs) != 2 {
		t.Fatalf("loaded %d programs, want 2", len(programs))
	}
	names := map[string]bool{}
	for _, program := range programs {
		names[program.Name] = true
	}
	if !names["startup-spell"] || !names["heal-after-attack"] {
		t.Fatalf("unexpected programs: %v", names)
	}
}
