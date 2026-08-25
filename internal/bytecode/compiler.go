package bytecode

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bytecode-example/internal/engine"
)

type programDocument struct {
	Version      int                   `json:"version"`
	Name         string                `json:"name"`
	Trigger      triggerDocument       `json:"trigger"`
	Instructions []instructionDocument `json:"instructions"`
}

type triggerDocument struct {
	Kind       TriggerKind      `json:"kind"`
	EveryTicks uint64           `json:"every_ticks,omitempty"`
	Event      engine.EventKind `json:"event,omitempty"`
}

type instructionDocument struct {
	Op    string `json:"op"`
	Value *int32 `json:"value,omitempty"`
}

// CompileJSON validates the public authoring format and compiles it to bytecode.
func CompileJSON(reader io.Reader) (*Program, error) {
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var document programDocument
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode JSON: multiple JSON values are not allowed")
		}
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	if document.Version != 1 {
		return nil, fmt.Errorf("unsupported program version %d", document.Version)
	}
	if len(document.Instructions) > maxProgramInstructions {
		return nil, fmt.Errorf("program has %d instructions; limit is %d", len(document.Instructions), maxProgramInstructions)
	}

	trigger := Trigger{
		Kind: document.Trigger.Kind, EveryTicks: document.Trigger.EveryTicks, Event: document.Trigger.Event,
	}
	instructions := make([]Instruction, 0, len(document.Instructions))
	for index, source := range document.Instructions {
		instruction, err := compileInstruction(source)
		if err != nil {
			return nil, fmt.Errorf("instruction %d: %w", index, err)
		}
		instructions = append(instructions, instruction)
	}
	return NewProgram(document.Name, trigger, instructions...)
}

func compileInstruction(source instructionDocument) (Instruction, error) {
	op := strings.TrimSpace(source.Op)
	needsValue := op == "push_int" || op == "push_entity"
	if needsValue && source.Value == nil {
		return Instruction{}, fmt.Errorf("operation %q requires value", op)
	}
	if !needsValue && source.Value != nil {
		return Instruction{}, fmt.Errorf("operation %q does not accept value", op)
	}

	switch op {
	case "push_int":
		return PushInt(*source.Value), nil
	case "push_entity":
		return PushEntity(engine.EntityID(*source.Value)), nil
	case "event_source":
		return EventSource(), nil
	case "event_target":
		return EventTarget(), nil
	case "event_amount":
		return EventAmount(), nil
	case "self":
		return Self(), nil
	case "get_health":
		return GetHealth(), nil
	case "get_wisdom":
		return GetWisdom(), nil
	case "get_attack":
		return GetAttack(), nil
	case "add":
		return Add(), nil
	case "sub":
		return Sub(), nil
	case "set_health":
		return SetHealth(), nil
	case "set_wisdom":
		return SetWisdom(), nil
	case "set_attack":
		return SetAttack(), nil
	case "move":
		return Move(), nil
	case "damage":
		return Damage(), nil
	case "play_sound":
		return PlaySound(), nil
	case "spawn_particles":
		return SpawnParticles(), nil
	case "heal":
		return Heal(), nil
	case "halt":
		return Halt(), nil
	default:
		return Instruction{}, fmt.Errorf("unknown operation %q", op)
	}
}

// LoadDirectory compiles all .json programs in deterministic filename order.
// Invalid files and duplicate names are reported without hiding valid programs.
func LoadDirectory(path string) ([]*Program, []error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, []error{fmt.Errorf("read scripts directory %q: %w", path, err)}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	programs := make([]*Program, 0, len(entries))
	issues := make([]error, 0)
	names := make(map[string]string)
	for _, entry := range entries {
		if entry.IsDir() || strings.ToLower(filepath.Ext(entry.Name())) != ".json" {
			continue
		}
		filename := filepath.Join(path, entry.Name())
		file, err := os.Open(filename)
		if err != nil {
			issues = append(issues, fmt.Errorf("open %s: %w", filename, err))
			continue
		}
		program, compileErr := CompileJSON(file)
		closeErr := file.Close()
		if compileErr != nil {
			issues = append(issues, fmt.Errorf("compile %s: %w", filename, compileErr))
			continue
		}
		if closeErr != nil {
			issues = append(issues, fmt.Errorf("close %s: %w", filename, closeErr))
			continue
		}
		if previous, duplicate := names[program.Name]; duplicate {
			issues = append(issues, fmt.Errorf("compile %s: duplicate program name %q (already in %s)", filename, program.Name, previous))
			continue
		}
		names[program.Name] = filename
		programs = append(programs, program)
	}
	return programs, issues
}
