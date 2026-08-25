# Extensible Bytecode Engine

This educational Go project is based on the book _Game Programming Patterns_,
by Robert Nystrom. It separates a deterministic game loop from a bytecode VM.
Scripts do not receive pointers to the world: they produce commands, and the
engine validates and applies each execution as a transaction.

## Running the project

Go 1.26 or later is required.

```sh
go run ./cmd/game
```

The command starts an educational dashboard at `http://127.0.0.1:9090`. Open
that URL in a browser, configure each fighter, choose the run mode and, for
continuous mode, the tick speed, then start the match. Names, kinds, positions,
health, wisdom, attack, and script assignments are editable while the match is
idle. The compact roster supports between 2 and 32 fighters; use **Add entity**,
**Edit**, and **Remove** to manage it.
The default is continuous mode with 500 ms ticks. The dashboard stays available
after one fighter remains and the process runs until it receives a sigterm. The
startup defaults can be changed:

```sh
go run ./cmd/game -tick 1s -scripts ./scripts -http 127.0.0.1:9090
```

The `-tick` value seeds the continuous-mode browser form and must use whole
milliseconds between 100 ms and 10 seconds. Once started, a continuous match can
be paused and resumed. Step-by-step mode has no speed setting and advances
exactly one tick per click. After completion, **New match** clears the previous
frames and creates a fresh world, engine, and bytecode runtime.

Scripts are read only at startup. An invalid file is reported and ignored; a
runtime failure disables only the affected entity/program pair.

## Browser observatory

The dependency-free browser UI is embedded in the Go binary. It displays:

- the animated grid, health, stats, movement, combat, deaths, sounds, and particles;
- shared start, pause/resume, and single-tick controls for every connected tab;
- the ordered phases of every deterministic tick;
- dispatched events, atomic command batches, and events deferred to the next tick;
- loaded program triggers and disassembled bytecode;
- every VM instruction with its byte offset, operand, stack before and after,
  emitted command, and failure state.

The browser receives completed tick frames and authoritative control state over
server-sent events. The latest 256 frames are retained for new or reconnecting
tabs. Rendering remains observational: the UI only sees detached snapshots and
diagnostics. Control commands schedule deterministic engine ticks but cannot
mutate the world directly.

## Match control API

The dashboard sends serialized commands to `POST /api/match/commands`.
Continuous start includes a tick duration:

```json
{
  "action": "start",
  "mode": "continuous",
  "tick_ms": 500,
  "entities": [
    {
      "id": 1,
      "name": "Gandalf",
      "kind": "wizard",
      "x": 0,
      "y": 0,
      "health": 120,
      "wisdom": 100,
      "attack": 18,
      "scripts": ["startup-spell", "heal-after-attack"]
    },
    {
      "id": 2,
      "name": "Uglúk",
      "kind": "goblin",
      "x": 11,
      "y": 11,
      "health": 55,
      "wisdom": 25,
      "attack": 12,
      "scripts": ["heal-after-attack"]
    }
  ]
}
```

Step-by-step start omits it: `{"action":"start","mode":"step"}`. The remaining
commands are `{"action":"step"}`, `{"action":"pause"}`, `{"action":"resume"}`,
and `{"action":"reset"}` after completion. Successful responses and `control`
SSE events use the same state shape; `tick_ms` is omitted in step mode. Malformed
commands return HTTP 400 and commands that conflict with the current state
return HTTP 409. Reset also emits an SSE `reset` event so every connected tab
clears the previous match together.

The `entities` field is optional for API clients; omitting it uses the demo
defaults. The dashboard always sends its current editor values. The per-entity
`scripts` array contains names from the loaded program catalog. A start or
interval program runs separately for every entity that owns it. An event program
runs when an entity that owns it is the event target. All living fighters still
take their normal movement/combat turns regardless of script assignments.

## Game model

The world has 12×12 cells and defaults to a wizard, goblin, hobbit, dwarf, elf,
and human, but the idle editor accepts any roster of 2–32 fighters. Everyone
fights everyone else. On each tick, living entities act in ID order: they attack
an adjacent target or move one cell toward the nearest living target.

The tick order is:

1. events from the previous tick;
2. interval scripts;
3. movement and combat;
4. storage of new events for the next tick;
5. state output.

## Frontend format

The public contract is defined in `schema/program-v1.schema.json`. The frontend
generates one JSON document per program:

```json
{
  "version": 1,
  "name": "heal-after-attack",
  "trigger": { "kind": "event", "event": "attack" },
  "instructions": [
    { "op": "self" },
    { "op": "push_int", "value": 5 },
    { "op": "heal" }
  ]
}
```

Accepted triggers:

- `{"kind":"start"}`;
- `{"kind":"interval","every_ticks":5}`;
- `{"kind":"event","event":"attack"}`;
- `{"kind":"event","event":"death"}`.

`halt` is optional and is appended by the compiler. Event data can only be used
in programs with an `event` trigger.

## Stack and instructions

IDs and values are `int32`. In the table, the values on the right represent the
top of the stack.

| Instruction         | Before → after                  |
| ------------------- | ------------------------------- |
| `push_int value`    | `[] → [value]`                  |
| `push_entity value` | `[] → [entity]`                 |
| `self`              | `[] → [owning entity]`          |
| `event_source`      | `[] → [source]`                 |
| `event_target`      | `[] → [target]`                 |
| `event_amount`      | `[] → [amount]`                 |
| `get_health`        | `[entity] → [health]`           |
| `get_wisdom`        | `[entity] → [wisdom]`           |
| `get_attack`        | `[entity] → [attack]`           |
| `add` / `sub`       | `[left, right] → [result]`      |
| `set_health`        | `[entity, value] → []`          |
| `heal`              | `[entity, amount] → []`         |
| `set_wisdom`        | `[entity, value] → []`          |
| `set_attack`        | `[entity, value] → []`          |
| `move`              | `[entity, dx, dy] → []`         |
| `damage`            | `[source, target, amount] → []` |
| `play_sound`        | `[sound_id] → []`               |
| `spawn_particles`   | `[entity, particle_id] → []`    |

The `attack` and `death` events expose `source`, `target`, and `amount`. An event
produced during a tick only triggers scripts on the following tick, preventing
recursion within the same update.

`self` resolves to the entity that owns the current program assignment. It is
available to start, interval, and event programs, making one program reusable
across many entities.

`heal` clamps health to the entity's maximum and does nothing for dead entities.
`set_health` assigns an exact value but cannot revive a dead entity.

## Go assembler

Embedded Go code uses the same typed-instruction compiler:

```go
spell, err := bytecode.NewProgram(
    "heal-gandalf",
    bytecode.StartTrigger(),
    bytecode.PushInt(1),
    bytecode.PlaySound(),
    bytecode.Self(),
    bytecode.PushInt(50),
    bytecode.PushInt(50),
    bytecode.Add(),
    bytecode.SetHealth(),
)
```

## Extensibility

To add an operation:

1. reserve an opcode in `internal/bytecode/opcode.go` and declare its stack effect;
2. map the JSON name in `compiler.go`;
3. have the VM emit a new typed command;
4. validate and apply the command atomically in `internal/engine/command.go`;
5. update the JSON Schema and cover the compiler, VM, and command with tests.

This sequence keeps the VM decoupled from the world's mutable memory. The VM
only reads a snapshot, while the engine remains the authority over all changes.
