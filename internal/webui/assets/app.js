const colors = {
  wizard: '#a78bfa', goblin: '#84cc16', hobbit: '#f6c667',
  dwarf: '#fb923c', elf: '#5ee7f0', human: '#64e0a3'
};

const state = {
  tokens: new Map(), previous: new Map(), activity: [], seenExecutions: new Set(), phaseTimers: [],
  control: {status: 'idle', mode: 'continuous', tick_ms: 500}, commandPending: false,
  entityConfigurationLoaded: false, entities: [], programCatalog: [], editorEntity: null, editorIsNew: false
};

const $ = (selector) => document.querySelector(selector);
const escapeHTML = (value) => String(value ?? '').replace(/[&<>'"]/g, char => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', "'": '&#39;', '"': '&quot;'
}[char]));
const colorFor = (kind, id) => colors[kind] || `hsl(${(Number(id) * 67) % 360} 68% 66%)`;

const source = new EventSource('/events');
source.addEventListener('open', () => setConnection('live'));
source.addEventListener('error', () => setConnection('offline'));
source.addEventListener('catalog', event => renderCatalog(JSON.parse(event.data)));
source.addEventListener('control', event => renderControl(JSON.parse(event.data)));
source.addEventListener('reset', resetDashboard);
source.addEventListener('frame', event => renderFrame(JSON.parse(event.data)));

$('#tick-speed').addEventListener('change', updateSpeedControlsVisibility);
document.querySelectorAll('input[name="mode"]').forEach(input => {
  input.addEventListener('change', updateSpeedControlsVisibility);
});
$('#match-controls').addEventListener('submit', event => {
  event.preventDefault();
  submitMatchCommand();
});
$('#entity-editor').addEventListener('submit', event => {
  event.preventDefault();
  try {
    commitEntityEditor();
  } catch (error) {
    $('#entity-editor-error').textContent = error.message;
  }
});
$('#add-entity').addEventListener('click', startNewEntity);
$('#cancel-entity-edit').addEventListener('click', cancelEntityEdit);
$('#entity-configuration').addEventListener('click', event => {
  const button = event.target.closest('button[data-entity-id]');
  if (!button) return;
  const id = Number(button.dataset.entityId);
  if (button.dataset.action === 'edit') selectEntity(id);
  if (button.dataset.action === 'remove') removeEntity(id);
});

function updateSpeedControlsVisibility() {
  const stepMode = document.querySelector('input[name="mode"]:checked')?.value === 'step';
  $('#tick-speed-control').classList.toggle('hidden', stepMode);
  $('#custom-speed-control').classList.toggle('hidden', stepMode || $('#tick-speed').value !== 'custom');
}

function renderControl(control, preserveIdleSelection = false) {
  state.control = control;
  const status = $('#run-status');
  status.textContent = control.status;
  status.className = `pill ${control.status}`;

  const idle = control.status === 'idle';
  document.querySelector('.setup-card')?.classList.toggle('configuration-locked', !idle);
  const applyConfiguration = !idle || !preserveIdleSelection;
  document.querySelectorAll('input[name="mode"]').forEach(input => {
    if (applyConfiguration) input.checked = input.value === control.mode;
    input.disabled = !idle || state.commandPending;
  });
  const speed = $('#tick-speed');
  const customSpeed = $('#custom-tick-speed');
  if (applyConfiguration && control.mode === 'continuous') {
    const preset = [...speed.options].some(option => option.value === String(control.tick_ms));
    speed.value = preset ? String(control.tick_ms) : 'custom';
    customSpeed.value = control.tick_ms;
  }
  speed.disabled = !idle || state.commandPending;
  customSpeed.disabled = !idle || state.commandPending;
  document.querySelectorAll('.setup-card input, .setup-card select, .setup-card button').forEach(input => {
    input.disabled = !idle || state.commandPending;
  });
  updateEntityManagerControls();
  updateSpeedControlsVisibility();

  const button = $('#match-command');
  button.disabled = state.commandPending;
  if (state.commandPending) button.textContent = 'Sending…';
  else if (idle) button.textContent = 'Start match';
  else if (control.status === 'completed') button.textContent = 'New match';
  else if (control.mode === 'step') button.textContent = 'Next tick';
  else if (control.status === 'running') button.textContent = 'Pause';
  else if (control.status === 'paused') button.textContent = 'Continue';
}

async function submitMatchCommand() {
  if (state.commandPending) return;
  const controlBeforeCommand = state.control;
  let command;
  if (state.control.status === 'idle') {
    const mode = document.querySelector('input[name="mode"]:checked').value;
    let entities;
    try {
      entities = readEntityConfiguration();
    } catch (error) {
      $('#control-error').textContent = error.message;
      return;
    }
    command = {action: 'start', mode, entities};
    if (mode === 'continuous') {
      const selectedSpeed = $('#tick-speed').value;
      const tickMS = Number(selectedSpeed === 'custom' ? $('#custom-tick-speed').value : selectedSpeed);
      if (!Number.isInteger(tickMS) || tickMS < 100 || tickMS > 10000) {
        $('#control-error').textContent = 'Tick speed must be an integer between 100 and 10000 ms.';
        return;
      }
      command.tick_ms = tickMS;
    }
  } else if (state.control.status === 'completed') {
    command = {action: 'reset'};
  } else if (state.control.mode === 'step') {
    command = {action: 'step'};
  } else if (state.control.status === 'running') {
    command = {action: 'pause'};
  } else {
    command = {action: 'resume'};
  }

  state.commandPending = true;
  $('#control-error').textContent = '';
  renderControl(state.control, true);
  try {
    const response = await fetch('/api/match/commands', {
      method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(command)
    });
    const payload = await response.json();
    if (!response.ok) throw new Error(payload.error || `Command failed (${response.status})`);
    state.commandPending = false;
    renderControl(state.control === controlBeforeCommand ? payload : state.control);
  } catch (error) {
    state.commandPending = false;
    $('#control-error').textContent = error.message;
    renderControl(state.control, state.control.status === 'idle');
  }
}

function resetDashboard() {
  state.phaseTimers.forEach(clearTimeout);
  state.phaseTimers = [];
  state.tokens.forEach(token => token.remove());
  state.tokens.clear();
  state.previous.clear();
  state.activity = [];
  state.seenExecutions.clear();
  $('#effects-layer').replaceChildren();
  const board = $('#board');
  if (!board.querySelector('.empty-state')) {
    board.insertAdjacentHTML('beforeend', '<div class="empty-state">Waiting for tick zero…</div>');
  }
  $('#tick').textContent = '0';
  $('#survivors').textContent = '—';
  $('#dimensions').textContent = '— × —';
  $('#sound-indicator').querySelector('strong').textContent = 'quiet';
  $('#legend').replaceChildren();
  $('#entities').replaceChildren();
  $('#activity').innerHTML = '<p class="muted">No engine activity yet.</p>';
  $('#traces').innerHTML = '<p class="muted">Program executions will appear here.</p>';
  document.querySelectorAll('#phases > div').forEach(node => node.classList.remove('active', 'seen'));
  document.querySelectorAll('.program-state').forEach(status => {
    status.textContent = 'loaded';
    status.classList.remove('disabled');
  });
}

function setConnection(status) {
  const node = $('#connection');
  node.textContent = status;
  node.className = `status ${status === 'live' ? 'live' : status === 'offline' ? 'offline' : 'waiting'}`;
}

function renderCatalog(catalog) {
  state.programCatalog = catalog.programs || [];
  if (!state.entityConfigurationLoaded) {
    renderEntityConfiguration(catalog.entities || []);
    state.entityConfigurationLoaded = true;
  }
  $('#program-count').textContent = `${catalog.programs.length} loaded`;
  $('#issues').innerHTML = (catalog.issues || []).map(issue => `<div class="issue">${escapeHTML(issue)}</div>`).join('');
  $('#programs').innerHTML = catalog.programs.length ? catalog.programs.map(program => `
    <article class="program">
      <header><strong>${escapeHTML(program.name)}</strong><span>${escapeHTML(program.trigger)}</span><span class="program-state">loaded</span></header>
      <div class="instructions">
        ${program.instructions.map(instruction => `<div class="instruction">
          <span>${instruction.index}</span><span>@${instruction.offset}</span>
          <b>${escapeHTML(instruction.opcode)}</b><em>${instruction.operand ?? ''}</em>
        </div>`).join('')}
      </div>
    </article>`).join('') : '<p class="muted">No valid programs loaded.</p>';
}

function renderEntityConfiguration(entities) {
  state.entities = entities.map(entity => ({...entity, scripts: [...(entity.scripts || [])]}));
  renderEntityList();
  if (state.entities.length) selectEntity(state.entities[0].id);
  renderControl(state.control, true);
}

function readEntityConfiguration() {
  if (state.editorEntity) commitEntityEditor();
  if (state.entities.length < 2 || state.entities.length > 32) throw new Error('The roster must contain between 2 and 32 fighters.');
  const positions = new Set();
  return state.entities.map(entity => {
    const position = `${entity.x},${entity.y}`;
    if (positions.has(position)) throw new Error(`Two living entities cannot start at (${entity.x}, ${entity.y}).`);
    positions.add(position);
    return {...entity, scripts: [...entity.scripts]};
  });
}

function renderEntityList() {
  $('#entity-count').textContent = `${state.entities.length} / 32`;
  $('#entity-configuration').innerHTML = state.entities.map(entity => `
    <article class="entity-roster-row ${state.editorEntity?.id === entity.id && !state.editorIsNew ? 'selected' : ''}">
      <i style="--entity-color:${colorFor(entity.kind, entity.id)}"></i>
      <div class="roster-summary"><strong>${escapeHTML(entity.name)}</strong><span>#${entity.id} · ${escapeHTML(entity.kind)} · (${entity.x}, ${entity.y}) · HP ${entity.health} · WIS ${entity.wisdom} · ATK ${entity.attack}</span></div>
      <div class="roster-scripts">${entity.scripts.length ? entity.scripts.map(name => `<span>${escapeHTML(name)}</span>`).join('') : '<em>no scripts</em>'}</div>
      <div class="roster-actions"><button class="secondary-button" data-action="edit" data-entity-id="${entity.id}" type="button">Edit</button><button class="danger-button" data-action="remove" data-entity-id="${entity.id}" type="button">Remove</button></div>
    </article>`).join('');
  updateEntityManagerControls();
}

function selectEntity(id) {
  const entity = state.entities.find(candidate => candidate.id === id);
  if (!entity) return;
  state.editorEntity = {...entity, scripts: [...entity.scripts]};
  state.editorIsNew = false;
  populateEntityEditor();
  renderEntityList();
}

function startNewEntity() {
  if (state.entities.length >= 32) return;
  const usedIDs = new Set(state.entities.map(entity => entity.id));
  let id = 1;
  while (usedIDs.has(id)) id++;
  const occupied = new Set(state.entities.map(entity => `${entity.x},${entity.y}`));
  let x = 0, y = 0;
  for (let cell = 0; cell < 144; cell++) {
    x = cell % 12;
    y = Math.floor(cell / 12);
    if (!occupied.has(`${x},${y}`)) break;
  }
  state.editorEntity = {id, name: `Fighter ${id}`, kind: 'human', x, y, health: 50, wisdom: 50, attack: 10, scripts: []};
  state.editorIsNew = true;
  populateEntityEditor();
  renderEntityList();
}

function populateEntityEditor() {
  const entity = state.editorEntity;
  if (!entity) return;
  $('#entity-editor-title').textContent = state.editorIsNew ? 'New entity' : 'Edit entity';
  $('#editor-entity-id').textContent = `#${entity.id}`;
  ['name', 'kind', 'x', 'y', 'health', 'wisdom', 'attack'].forEach(field => {
    $(`#entity-editor [data-field="${field}"]`).value = entity[field];
  });
  $('#entity-script-options').innerHTML = state.programCatalog.length ? state.programCatalog.map(program => `
    <label><input type="checkbox" value="${escapeHTML(program.name)}" ${entity.scripts.includes(program.name) ? 'checked' : ''}><span><b>${escapeHTML(program.name)}</b><small>${escapeHTML(program.trigger)}</small></span></label>`).join('') : '<span class="muted">No valid scripts loaded.</span>';
  $('#entity-editor-error').textContent = '';
  $('#entity-editor').querySelector('button[type="submit"]').textContent = state.editorIsNew ? 'Add to roster' : 'Save entity';
  updateEntityManagerControls();
}

function commitEntityEditor() {
  if (!state.editorEntity) throw new Error('Choose an entity to edit.');
  const value = field => $(`#entity-editor [data-field="${field}"]`).value;
  const integer = (field, min, max) => {
    const parsed = Number(value(field));
    if (!Number.isInteger(parsed) || parsed < min || parsed > max) throw new Error(`${field} must be an integer between ${min} and ${max}.`);
    return parsed;
  };
  const name = value('name').trim();
  if (!name || name.length > 40) throw new Error('Name must contain 1 to 40 characters.');
  const entity = {
    id: state.editorEntity.id, name, kind: value('kind'), x: integer('x', 0, 11), y: integer('y', 0, 11),
    health: integer('health', 1, 100000), wisdom: integer('wisdom', 0, 100), attack: integer('attack', 0, 100000),
    scripts: [...document.querySelectorAll('#entity-script-options input:checked')].map(input => input.value)
  };
  if (state.entities.some(candidate => candidate.id !== entity.id && candidate.x === entity.x && candidate.y === entity.y)) {
    throw new Error(`Position (${entity.x}, ${entity.y}) is already occupied.`);
  }
  const index = state.entities.findIndex(candidate => candidate.id === entity.id);
  if (index >= 0) state.entities[index] = entity;
  else {
    if (state.entities.length >= 32) throw new Error('The roster already has the maximum of 32 entities.');
    state.entities.push(entity);
    state.entities.sort((left, right) => left.id - right.id);
  }
  state.editorEntity = {...entity, scripts: [...entity.scripts]};
  state.editorIsNew = false;
  $('#entity-editor-error').textContent = '';
  populateEntityEditor();
  renderEntityList();
}

function cancelEntityEdit() {
  const existing = state.entities.find(entity => entity.id === state.editorEntity?.id) || state.entities[0];
  if (existing) selectEntity(existing.id);
}

function removeEntity(id) {
  if (state.entities.length <= 2) {
    $('#entity-editor-error').textContent = 'A match requires at least two entities.';
    return;
  }
  state.entities = state.entities.filter(entity => entity.id !== id);
  const next = state.entities[0];
  if (state.editorEntity?.id === id && next) selectEntity(next.id);
  else renderEntityList();
}

function updateEntityManagerControls() {
  const locked = state.control.status !== 'idle' || state.commandPending;
  $('#add-entity').disabled = locked || state.entities.length >= 32;
  document.querySelectorAll('[data-action="remove"]').forEach(button => { button.disabled = locked || state.entities.length <= 2; });
}

function renderFrame(frame) {
  frame.entities ||= [];
  frame.phases ||= [];
  frame.dispatched_events ||= [];
  frame.batches ||= [];
  frame.executions ||= [];
  frame.batches.forEach(batch => {
    batch.commands ||= [];
    batch.queued_events ||= [];
    batch.effects ||= [];
  });
  $('#tick').textContent = frame.tick;
  $('#dimensions').textContent = `${frame.width} × ${frame.height}`;
  const survivors = frame.entities.filter(entity => entity.alive).length;
  $('#survivors').textContent = survivors;
  if (frame.status === 'completed') setConnection('live');

  animatePhases(frame.phases);
  updateBoard(frame);
  renderEntities(frame.entities);
  addFrameActivity(frame);
  renderExecutions(frame);
}

function animatePhases(phases) {
  state.phaseTimers.forEach(clearTimeout);
  state.phaseTimers = [];
  document.querySelectorAll('#phases > div').forEach(node => node.classList.remove('active', 'seen'));
  const visible = phases.filter(phase => phase !== 'startup');
  visible.forEach((phase, index) => {
    state.phaseTimers.push(setTimeout(() => {
      document.querySelectorAll('#phases > div').forEach(node => node.classList.remove('active'));
      const node = document.querySelector(`[data-phase="${phase}"]`);
      if (node) node.classList.add('active', 'seen');
    }, index * 75));
  });
}

function updateBoard(frame) {
  const board = $('#board');
  board.style.setProperty('--cols', frame.width || 1);
  board.style.setProperty('--rows', frame.height || 1);
  board.querySelector('.empty-state')?.remove();
  const currentIDs = new Set(frame.entities.map(entity => String(entity.id)));

  frame.entities.forEach(entity => {
    const id = String(entity.id);
    let token = state.tokens.get(id);
    if (!token) {
      token = document.createElement('div');
      token.className = 'token';
      token.textContent = entity.name.slice(0, 2).toUpperCase();
      token.dataset.name = entity.name;
      token.style.setProperty('--entity-color', colorFor(entity.kind, entity.id));
      board.appendChild(token);
      state.tokens.set(id, token);
    }
    const previous = state.previous.get(id);
    token.style.left = `${entity.x / frame.width * 100}%`;
    token.style.top = `${entity.y / frame.height * 100}%`;
    token.classList.toggle('dead', !entity.alive);
    if (previous && entity.health < previous.health) animateClass(token, 'hurt');
    if (previous && entity.health > previous.health) animateClass(token, 'healed');
  });

  for (const [id, token] of state.tokens) {
    if (!currentIDs.has(id)) {
      token.remove();
      state.tokens.delete(id);
    }
  }
  state.previous = new Map(frame.entities.map(entity => [String(entity.id), entity]));
  renderEffects(frame);
  $('#legend').innerHTML = frame.entities.map(entity => `<span><i style="--entity-color:${colorFor(entity.kind, entity.id)}"></i>${escapeHTML(entity.name)} · ${escapeHTML(entity.kind)}</span>`).join('');
}

function renderEffects(frame) {
  const byID = new Map(frame.entities.map(entity => [Number(entity.id), entity]));
  frame.batches.forEach(batch => {
    batch.commands.forEach(command => {
      if (command.kind === 'damage') drawAttack(byID.get(Number(command.source_id)), byID.get(Number(command.target_id)), frame);
    });
    batch.effects.forEach(effect => {
      if (effect.kind === 'particles') burst(byID.get(Number(effect.entity_id)), frame);
      if (effect.kind === 'sound') pulseSound(effect.effect_id);
    });
  });
}

function drawAttack(sourceEntity, targetEntity, frame) {
  if (!sourceEntity || !targetEntity) return;
  const layer = $('#effects-layer');
  const x1 = (sourceEntity.x + .5) / frame.width * 100;
  const y1 = (sourceEntity.y + .5) / frame.height * 100;
  const x2 = (targetEntity.x + .5) / frame.width * 100;
  const y2 = (targetEntity.y + .5) / frame.height * 100;
  const rect = layer.getBoundingClientRect();
  const dx = (x2 - x1) / 100 * rect.width;
  const dy = (y2 - y1) / 100 * rect.height;
  const line = document.createElement('span');
  line.className = 'attack-line';
  line.style.left = `${x1}%`;
  line.style.top = `${y1}%`;
  line.style.width = `${Math.hypot(dx, dy)}px`;
  line.style.setProperty('--angle', `${Math.atan2(dy, dx)}rad`);
  layer.appendChild(line);
  setTimeout(() => line.remove(), 500);
}

function burst(entity, frame) {
  if (!entity) return;
  const layer = $('#effects-layer');
  for (let index = 0; index < 8; index++) {
    const particle = document.createElement('span');
    const angle = Math.PI * 2 * index / 8;
    particle.className = 'particle';
    particle.style.left = `${(entity.x + .5) / frame.width * 100}%`;
    particle.style.top = `${(entity.y + .5) / frame.height * 100}%`;
    particle.style.setProperty('--dx', `${Math.cos(angle) * 28}px`);
    particle.style.setProperty('--dy', `${Math.sin(angle) * 28}px`);
    layer.appendChild(particle);
    setTimeout(() => particle.remove(), 700);
  }
}

function pulseSound(id) {
  const node = $('#sound-indicator');
  node.querySelector('strong').textContent = `effect ${id}`;
  animateClass(node, 'pulse');
}

function animateClass(node, className) {
  node.classList.remove(className);
  void node.offsetWidth;
  node.classList.add(className);
  setTimeout(() => node.classList.remove(className), 650);
}

function renderEntities(entities) {
  $('#entities').innerHTML = entities.map(entity => {
    entity.scripts ||= [];
    const percent = entity.max_health ? Math.max(0, entity.health / entity.max_health * 100) : 0;
    return `<article class="entity-card ${entity.alive ? '' : 'dead'}" style="--entity-color:${colorFor(entity.kind, entity.id)}">
      <div class="entity-name"><i></i><strong>${escapeHTML(entity.name)}</strong><small>#${entity.id}</small></div>
      <div class="health-track"><span style="width:${percent}%"></span></div>
      <div class="entity-stats">
        <div><small>HP</small><b>${entity.health}/${entity.max_health}</b></div>
        <div><small>WIS</small><b>${entity.wisdom}</b></div>
        <div><small>ATK</small><b>${entity.attack}</b></div>
        <div><small>X</small><b>${entity.x}</b></div>
        <div><small>Y</small><b>${entity.y}</b></div>
        <div><small>State</small><b>${entity.alive ? 'alive' : 'dead'}</b></div>
      </div>
      <div class="entity-script-list">${entity.scripts.length ? entity.scripts.map(name => `<span>${escapeHTML(name)}</span>`).join('') : '<em>no scripts</em>'}</div>
    </article>`;
  }).join('');
}

function addFrameActivity(frame) {
  frame.dispatched_events.forEach(event => addActivity(frame.tick, `dispatch ${describeEvent(event)}`, 'event'));
  frame.batches.forEach(batch => {
    batch.commands.forEach(command => addActivity(frame.tick, `${batch.phase}: ${describeCommand(command)}`, 'command'));
    batch.queued_events.forEach(event => addActivity(frame.tick, `queued for tick ${frame.tick + 1}: ${describeEvent(event)}`, 'event'));
    batch.effects.forEach(effect => addActivity(frame.tick, `${effect.kind} effect #${effect.effect_id}${effect.entity_id ? ` on entity #${effect.entity_id}` : ''}`, 'effect'));
  });
  frame.executions.filter(execution => execution.error).forEach(execution => addActivity(frame.tick, `${execution.program} disabled for entity #${execution.entity_id}: ${execution.error}`, 'error'));
  if (frame.status === 'completed') addActivity(frame.tick, 'simulation completed — one fighter remains', 'event');
  renderActivity();
}

function addActivity(tick, text, type) {
  state.activity.unshift({tick, text, type});
  if (state.activity.length > 80) state.activity.length = 80;
}

function renderActivity() {
  $('#activity').innerHTML = state.activity.length ? state.activity.map(item => `<div class="activity-entry ${item.type}"><time>T${item.tick}</time><p>${escapeHTML(item.text)}</p></div>`).join('') : '<p class="muted">No engine activity yet.</p>';
}

function renderExecutions(frame) {
  const container = $('#traces');
  if (frame.executions.length && container.querySelector('.muted')) container.innerHTML = '';
  frame.executions.forEach((execution, index) => {
    execution.steps ||= [];
    execution.steps.forEach(step => { step.commands ||= []; });
    const key = `${frame.sequence}:${index}`;
    if (state.seenExecutions.has(key)) return;
    state.seenExecutions.add(key);
    const node = document.createElement('article');
    node.className = `execution ${execution.error ? 'failed' : ''}`;
    node.innerHTML = `
      <header><strong>${escapeHTML(execution.program)}</strong><span>entity #${execution.entity_id}</span><span>T${frame.tick} · ${escapeHTML(execution.cause)}</span><span>${escapeHTML(execution.trigger)}</span><span class="result">${execution.error ? 'disabled' : execution.applied ? 'committed' : 'executed'}</span></header>
      ${execution.error ? `<div class="trace-error">${escapeHTML(execution.error)}</div>` : ''}
      <table class="trace-table"><thead><tr><th># / byte</th><th>instruction</th><th>stack before</th><th>stack after</th><th>emitted command</th></tr></thead>
      <tbody>${execution.steps.map(step => `<tr>
        <td>${step.index} / @${step.offset}</td>
        <td><b>${escapeHTML(step.opcode)}</b>${step.operand === undefined ? '' : ` ${step.operand}`}${step.error ? `<br><span class="trace-error">${escapeHTML(step.error)}</span>` : ''}</td>
        <td class="stack">${escapeHTML(stackText(step.stack_before))}</td>
        <td class="stack">${escapeHTML(stackText(step.stack_after))}</td>
        <td class="emitted">${escapeHTML(step.commands.map(describeCommand).join('; ') || '—')}</td>
      </tr>`).join('')}</tbody></table>`;
    container.prepend(node);
    while (container.querySelectorAll('.execution').length > 24) container.lastElementChild.remove();
  });
}

function stackText(stack) { return !stack?.length ? '[]' : `[${stack.join(', ')}] ← top`; }
function describeEvent(event) { return `${event.kind} source #${event.source || 'world'} → target #${event.target}, amount ${event.amount}`; }
function describeCommand(command) {
  switch (command.kind) {
    case 'move': return `move #${command.entity_id} by (${command.dx}, ${command.dy})`;
    case 'damage': return `damage #${command.source_id || 'world'} → #${command.target_id} by ${command.value}`;
    case 'heal': return `heal #${command.entity_id} by ${command.value}`;
    case 'set_health': case 'set_wisdom': case 'set_attack': return `${command.kind} #${command.entity_id} = ${command.value}`;
    case 'play_sound': return `play_sound #${command.effect_id}`;
    case 'spawn_particles': return `spawn_particles #${command.effect_id} on #${command.entity_id}`;
    default: return command.kind;
  }
}
