const colors = {
  wizard: '#a78bfa', goblin: '#84cc16', hobbit: '#f6c667',
  dwarf: '#fb923c', elf: '#5ee7f0', human: '#64e0a3'
};

const state = {
  tokens: new Map(), previous: new Map(), activity: [], seenExecutions: new Set(), phaseTimers: [],
  control: {status: 'idle', mode: 'continuous', tick_ms: 500}, commandPending: false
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
    command = {action: 'start', mode};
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
    status.textContent = 'enabled';
    status.classList.remove('disabled');
  });
}

function setConnection(status) {
  const node = $('#connection');
  node.textContent = status;
  node.className = `status ${status === 'live' ? 'live' : status === 'offline' ? 'offline' : 'waiting'}`;
}

function renderCatalog(catalog) {
  $('#program-count').textContent = `${catalog.programs.length} loaded`;
  $('#issues').innerHTML = (catalog.issues || []).map(issue => `<div class="issue">${escapeHTML(issue)}</div>`).join('');
  $('#programs').innerHTML = catalog.programs.length ? catalog.programs.map(program => `
    <article class="program">
      <header><strong>${escapeHTML(program.name)}</strong><span>${escapeHTML(program.trigger)}</span><span class="program-state">enabled</span></header>
      <div class="instructions">
        ${program.instructions.map(instruction => `<div class="instruction">
          <span>${instruction.index}</span><span>@${instruction.offset}</span>
          <b>${escapeHTML(instruction.opcode)}</b><em>${instruction.operand ?? ''}</em>
        </div>`).join('')}
      </div>
    </article>`).join('') : '<p class="muted">No valid programs loaded.</p>';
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
  frame.executions.filter(execution => execution.error).forEach(execution => addActivity(frame.tick, `${execution.program} disabled: ${execution.error}`, 'error'));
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
    if (execution.disabled) markProgramDisabled(execution.program);
    const node = document.createElement('article');
    node.className = `execution ${execution.error ? 'failed' : ''}`;
    node.innerHTML = `
      <header><strong>${escapeHTML(execution.program)}</strong><span>T${frame.tick} · ${escapeHTML(execution.cause)}</span><span>${escapeHTML(execution.trigger)}</span><span class="result">${execution.error ? 'disabled' : execution.applied ? 'committed' : 'executed'}</span></header>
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

function markProgramDisabled(name) {
  document.querySelectorAll('.program').forEach(program => {
    const title = program.querySelector('header strong');
    if (title?.textContent !== name) return;
    const status = program.querySelector('.program-state');
    status.textContent = 'disabled';
    status.classList.add('disabled');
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
