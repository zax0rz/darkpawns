// /map: the route planner and the chart. Everything here is computed in the
// browser from routes.json with the same planner that writes the Directions
// page, so the two always give the same answer.
import { Planner, type Abilities, type Route, type RoutesData, type Style } from '../../lib/routes/planner.ts';
import { Chart, type View } from './chart.ts';

const MARKET_SQUARE = 8046;
const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T;

const form = $<HTMLFormElement>('route-form');
const fromInput = $<HTMLInputElement>('route-from');
const toInput = $<HTMLInputElement>('route-to');
const places = $<HTMLDataListElement>('route-places');
const result = $('route-result');
const placePanel = $('place-panel');
const status = $('map-status');
const canvas = $<HTMLCanvasElement>('map-canvas');
const levelLabel = $('map-level');

let planner: Planner;
let chart: Chart;
let current: Route | null = null;
const zoneLabel = new Map<number, { label: string; levels: string | null }>();
const byLabel = new Map<string, number>();

function shortZone(name: string) {
  let n = name.replace(/\((?:I|X|-N\/A-)\)\s*/g, '').replace(/\s*\([A-Z][^)]*\)\s*$/, '').trim();
  const m = n.match(/^\((\d+(?:-\d+)?\+?)\)\s*(.*)$/);
  return m ? { label: m[2], levels: m[1] } : { label: n, levels: null };
}

function placeName(vnum: number) {
  const room = planner.room(vnum);
  if (!room) return `#${vnum}`;
  return `${room.n} (#${vnum}), ${zoneLabel.get(room.z)?.label ?? ''}`.replace(/, $/, '');
}

// ---- reading the form -------------------------------------------------------
type Place = { room: number } | { zone: number };

function parsePlace(text: string): Place | null {
  const t = text.trim();
  const vnum = t.match(/#?(\d{1,6})\b/);
  if (vnum && planner.room(Number(vnum[1]))) return { room: Number(vnum[1]) };
  if (byLabel.has(t.toLowerCase())) return { zone: byLabel.get(t.toLowerCase())! };
  const lower = t.toLowerCase();
  for (const [label, zone] of byLabel) if (label.includes(lower) && lower.length >= 3) return { zone };
  return null;
}

function abilities(): Abilities {
  const data = new FormData(form);
  return {
    level: Math.min(30, Math.max(1, Number(data.get('level')) || 1)),
    waterwalk: data.get('waterwalk') === 'on',
    pick: data.get('pick') === 'on',
    breathe: data.get('breathe') === 'on',
  };
}

const style = (): Style => (new FormData(form).get('style') as Style) || 'shortest';

function remember() {
  try {
    const who = abilities();
    localStorage.setItem('dp-map-character', JSON.stringify({ ...who, style: style() }));
  } catch { /* storage can be unavailable; the form still works */ }
}

function recall() {
  try {
    const saved = JSON.parse(localStorage.getItem('dp-map-character') ?? 'null');
    if (!saved) return;
    (form.elements.namedItem('level') as HTMLInputElement).value = String(saved.level ?? 10);
    for (const k of ['waterwalk', 'pick', 'breathe']) (form.elements.namedItem(k) as HTMLInputElement).checked = !!saved[k];
    const radio = form.querySelector<HTMLInputElement>(`input[name="style"][value="${saved.style}"]`);
    if (radio) radio.checked = true;
  } catch { /* ignore */ }
}

// ---- planning -----------------------------------------------------------------
function plan(from: Place, to: Place): Route | null {
  const who = abilities();
  const start = 'room' in from ? from.room : nearestRoom(from.zone);
  if (start === null) return null;
  return 'room' in to ? planner.plan(start, to.room, who, style()) : planner.planToZone(start, to.zone, who, style());
}

function nearestRoom(zone: number): number | null {
  const route = planner.planToZone(MARKET_SQUARE, zone, { level: 30, waterwalk: true, breathe: true, pick: true });
  return route?.to ?? null;
}

function run(push = true) {
  const from = parsePlace(fromInput.value);
  const to = parsePlace(toInput.value);
  if (!from || !to) {
    showProblem(!from ? `"${fromInput.value}" is not a place on the map. Try a zone name or a room number like #8046.` : `"${toInput.value}" is not a place on the map. Try a zone name or a room number like #11298.`);
    return;
  }
  const route = plan(from, to);
  if (!route) {
    const loose = planLoosely(from, to);
    showProblem(loose
      ? `There is no way there for this character. ${needs(loose)}`
      : 'No exits lead from there to there. Some places are reached only by portal or spell.');
    chart.setRoute(null);
    return;
  }
  current = route;
  remember();
  renderRoute(route);
  renderArrival(route.to);
  chart.setRoute(route);
  if (push) {
    const url = new URL(location.href);
    url.search = '';
    url.searchParams.set('from', String(route.from));
    url.searchParams.set('to', String(route.to));
    history.replaceState(null, '', url);
  }
  status.textContent = `Route found: ${route.steps.length} steps.`;
}

function planLoosely(from: Place, to: Place) {
  const start = 'room' in from ? from.room : nearestRoom(from.zone);
  if (start === null) return null;
  const all: Abilities = { level: 1, waterwalk: true, breathe: true, pick: true };
  return 'room' in to ? planner.plan(start, to.room, all) : planner.planToZone(start, to.zone, all);
}

function needs(route: Route) {
  const kinds = new Set(route.warnings.map((w) => w.kind));
  const list = [kinds.has('water') && 'waterwalk, fly, or a boat', kinds.has('underwater') && 'water breathing', kinds.has('locked') && 'a way through a locked door'].filter(Boolean);
  return list.length ? `It needs ${list.join(', and ')}.` : 'A guard or a gate stops this character on the way.';
}

// ---- rendering ----------------------------------------------------------------
function el(tag: string, attrs: Record<string, string> = {}, ...children: (Node | string)[]) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
  node.append(...children);
  return node;
}

function showProblem(text: string) {
  result.replaceChildren(el('p', { class: 'route-problem' }, text));
  status.textContent = text;
}

function copyButton(label: string, text: () => string) {
  const button = el('button', { type: 'button', class: 'btn-primary' }, label) as HTMLButtonElement;
  button.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(text());
      status.textContent = 'Copied.';
      button.textContent = 'Copied';
      setTimeout(() => { button.textContent = label; }, 1600);
    } catch {
      status.textContent = 'Copy is unavailable here. Select the commands and copy them yourself.';
    }
  });
  return button;
}

function renderRoute(route: Route) {
  const dest = planner.room(route.to)!;
  const commands = el('p', { class: 'route-commands' });
  route.commands.forEach((c, i) => {
    if (i) commands.append(el('span', { class: 'route-then' }, 'then'));
    commands.append(el('code', {}, c));
  });
  const warnings = route.warnings.filter((w) => w.kind !== 'levels').slice(0, 6);
  const levelZones = route.warnings.filter((w) => w.kind === 'levels').map((w) => w.text.replace(/^Passes through /, '').replace(/\.$/, ''));
  const summary = el('p', { class: 'route-summary' }, `${route.steps.length} ${route.steps.length === 1 ? 'step' : 'steps'}, about ${route.movement} movement. Arrives at ${dest.n} (#${route.to}).`);
  const legs = el('ol', { class: 'route-legs' }, ...route.legs.map((leg) => {
    const z = zoneLabel.get(leg.zone);
    return el('li', {}, el('span', {}, z?.label ?? leg.name, ...(z?.levels ? [' ', el('span', { class: 'route-levels' }, z.levels)] : [])), el('code', {}, leg.walk));
  }));
  const actions = el('div', { class: 'route-actions' },
    copyButton('Copy commands', () => route.commands.join('\n')),
    (() => {
      const b = el('button', { type: 'button', class: 'btn-secondary' }, 'Copy link') as HTMLButtonElement;
      b.addEventListener('click', async () => {
        try { await navigator.clipboard.writeText(location.href); status.textContent = 'Link copied.'; } catch { status.textContent = 'Copy is unavailable here.'; }
      });
      return b;
    })());
  result.replaceChildren(
    el('h2', { class: 'route-heading' }, 'Type this'),
    commands,
    summary,
    actions,
    ...(warnings.length || levelZones.length ? [el('ul', { class: 'route-warnings' },
      ...warnings.map((w) => el('li', { 'data-kind': w.kind }, w.text)),
      ...(levelZones.length ? [el('li', { 'data-kind': 'levels' }, `Passes through zones above your level: ${levelZones.join(', ')}.`)] : []))] : []),
    el('h3', { class: 'route-subheading' }, 'Zone by zone'),
    legs,
  );
}

function renderArrival(vnum: number) {
  const room = planner.room(vnum);
  if (!room) return;
  const zone = room.z;
  const z = zoneLabel.get(zone);
  const who = abilities();
  const members: number[] = [];
  for (const [v, r] of Object.entries(planner.data.rooms)) if (r.z === zone) members.push(Number(v));

  const neighbours = new Set<number>();
  for (const m of members) for (const [, to] of planner.room(m)!.x) { const t = planner.room(to); if (t && t.z !== zone) neighbours.add(t.z); }
  const ways = [...neighbours].map((nz) => ({ nz, route: planner.planToZone(vnum, nz, who) }))
    .filter((w) => w.route).sort((a, b) => a.route!.steps.length - b.route!.steps.length).slice(0, 6);

  const dangers = members.flatMap((m) => (planner.room(m)!.a ?? []).map(([, lvl, name]) => ({ m, lvl, name })))
    .filter((d, i, all) => all.findIndex((o) => o.name === d.name) === i)
    .sort((a, b) => b.lvl - a.lvl).slice(0, 4)
    .map((d) => ({ ...d, route: planner.plan(vnum, d.m, { ...who, breathe: true }) }));

  const shops = members.flatMap((m) => (planner.room(m)!.k ?? []).map((name) => ({ m, name })))
    .slice(0, 5).map((s) => ({ ...s, route: planner.plan(vnum, s.m, who) }));

  const row = (label: Node | string, route: Route | null) => el('li', {}, el('span', {}, label), route ? el('code', {}, route.commands.join(' ') || 'here') : el('span', { class: 'route-levels' }, 'no way for you'));
  const cap = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

  placePanel.replaceChildren(
    el('h2', {}, z?.label ?? `Zone ${zone}`),
    el('p', { class: 'place-meta' }, `${z?.levels ? `Levels ${z.levels}. ` : ''}You arrive at ${room.n} (#${vnum}).`),
    ...(ways.length ? [el('h3', {}, 'Ways out'), el('ol', { class: 'place-list' }, ...ways.map((w) => row(zoneLabel.get(w.nz)?.label ?? `Zone ${w.nz}`, w.route)))] : []),
    ...(dangers.length ? [el('h3', {}, 'What attacks on sight'), el('ol', { class: 'place-list place-danger' }, ...dangers.map((d) => row(el('span', {}, el('strong', {}, cap(d.name)), ' ', el('span', { class: d.lvl > who.level ? 'route-hot' : 'route-levels' }, `level ${d.lvl}`)), d.route)))] : []),
    ...(shops.length ? [el('h3', {}, 'Shops'), el('ol', { class: 'place-list' }, ...shops.map((s) => row(cap(s.name), s.route)))] : [el('p', { class: 'place-meta' }, 'No shops in this zone.')]),
    el('p', { class: 'place-links' }, el('a', { href: `/zones/${zone}/` }, 'Zone record'), ' ', el('a', { href: `/rooms/${vnum}/` }, `Room #${vnum}`)),
  );
  placePanel.hidden = false;
}

function renderRoomCard(vnum: number) {
  const room = planner.room(vnum);
  if (!room) return;
  const toHere = el('button', { type: 'button', class: 'btn-primary' }, 'Route here') as HTMLButtonElement;
  toHere.addEventListener('click', () => { toInput.value = `#${vnum}`; run(); });
  const fromHere = el('button', { type: 'button', class: 'btn-secondary' }, 'Start here') as HTMLButtonElement;
  fromHere.addEventListener('click', () => { fromInput.value = `#${vnum}`; chart.setMarkers(vnum, current?.to ?? null); if (toInput.value) run(); });
  const card = $('room-card');
  card.replaceChildren(
    el('p', { class: 'room-card-name' }, room.n),
    el('p', { class: 'place-meta' }, `#${vnum}, ${zoneLabel.get(room.z)?.label ?? ''}${room.k ? `. Shop: ${room.k.join(', ')}` : ''}${room.a ? `. Aggressive: ${room.a.map(([, l, n]) => `${n} (${l})`).join(', ')}` : ''}.`),
    el('div', { class: 'route-actions' }, toHere, fromHere, el('a', { href: `/rooms/${vnum}/` }, 'Room record')),
  );
  card.hidden = false;
}

function updateLevel() {
  const level = chart.level;
  levelLabel.textContent = chart.view === 'atlas' ? 'All levels' : level === 0 ? 'Ground level' : level > 0 ? `${level} up` : `${-level} below`;
  const levels = chart.levelsHere();
  ($('map-level-up') as HTMLButtonElement).disabled = chart.view === 'atlas' || !levels.some((l) => l > level);
  ($('map-level-down') as HTMLButtonElement).disabled = chart.view === 'atlas' || !levels.some((l) => l < level);
}

// ---- start ----------------------------------------------------------------------
async function main() {
  status.textContent = 'Loading the world…';
  const res = await fetch('/map/routes.json');
  if (!res.ok) throw new Error(`routes.json ${res.status}`);
  const data = (await res.json()) as RoutesData;
  planner = new Planner(data);

  for (const [id, zone] of Object.entries(data.zones)) {
    const s = shortZone(zone.name);
    zoneLabel.set(Number(id), s);
  }
  const zonesWithRooms = new Set(Object.values(data.rooms).map((r) => r.z));
  const options: HTMLOptionElement[] = [];
  for (const [id, z] of [...zoneLabel].sort((a, b) => a[1].label.localeCompare(b[1].label))) {
    if (!zonesWithRooms.has(id)) continue;
    const label = z.levels ? `${z.label} (${z.levels})` : z.label;
    byLabel.set(label.toLowerCase(), id);
    byLabel.set(z.label.toLowerCase(), id);
    options.push(el('option', { value: label }) as HTMLOptionElement);
  }
  options.unshift(el('option', { value: placeName(MARKET_SQUARE) }) as HTMLOptionElement);
  places.replaceChildren(...options);

  const rooms = new Map(Object.entries(data.rooms).map(([k, v]) => [Number(k), v]));
  chart = new Chart({
    canvas,
    rooms,
    zoneNames: zoneLabel,
    onPick: (vnum) => { chart.select(vnum); renderRoomCard(vnum); },
    onView: updateLevel,
  });

  recall();
  const params = new URLSearchParams(location.search);
  const from = Number(params.get('from')) || MARKET_SQUARE;
  fromInput.value = placeName(from);
  if (params.get('to')) {
    toInput.value = placeName(Number(params.get('to')));
    run(false);
  } else if (params.get('room')) {
    const vnum = Number(params.get('room'));
    chart.focusRoom(vnum);
    chart.select(vnum);
    renderRoomCard(vnum);
    status.textContent = `Showing ${placeName(vnum)}.`;
  } else if (params.get('zone')) {
    const zone = Number(params.get('zone'));
    chart.focusZone(zone);
    const label = zoneLabel.get(zone);
    if (label) toInput.value = label.levels ? `${label.label} (${label.levels})` : label.label;
    status.textContent = `Showing ${label?.label ?? `zone ${zone}`}.`;
  } else {
    chart.setMarkers(MARKET_SQUARE, null);
    chart.focusRoom(MARKET_SQUARE, 12);
    status.textContent = 'Ready. Pick a destination.';
  }
  updateLevel();

  form.addEventListener('submit', (e) => { e.preventDefault(); run(); });
  form.addEventListener('change', (e) => {
    const t = e.target as HTMLElement;
    if (t !== fromInput && t !== toInput && current) run();
    else remember();
  });
  $('route-swap').addEventListener('click', () => { [fromInput.value, toInput.value] = [toInput.value, fromInput.value]; if (fromInput.value && toInput.value) run(); });
  for (const b of document.querySelectorAll<HTMLButtonElement>('[data-destination]')) {
    b.addEventListener('click', () => { toInput.value = placeName(Number(b.dataset.destination)); run(); });
  }
  $('map-zoom-in').addEventListener('click', () => chart.zoomBy(1.5));
  $('map-zoom-out').addEventListener('click', () => chart.zoomBy(1 / 1.5));
  $('map-level-up').addEventListener('click', () => chart.stepLevel(1));
  $('map-level-down').addEventListener('click', () => chart.stepLevel(-1));
  let atlasLoaded = false;
  for (const tab of document.querySelectorAll<HTMLButtonElement>('[data-view]')) {
    tab.addEventListener('click', async () => {
      const view = tab.dataset.view as View;
      if (view === 'atlas' && !atlasLoaded) {
        status.textContent = 'Loading the atlas…';
        const graph = await (await fetch('/map/world-graph.json')).json() as { rooms: { id: number; x: number; y: number }[] };
        const atlas = new Map(graph.rooms.filter((r) => rooms.has(r.id)).map((r) => [r.id, [r.x / 6, r.y / 6] as [number, number]]));
        chart.setAtlas(atlas);
        atlasLoaded = true;
      }
      for (const t of document.querySelectorAll<HTMLButtonElement>('[data-view]')) t.setAttribute('aria-pressed', String(t === tab));
      document.documentElement.dataset.mapView = view;
      chart.setView(view);
      updateLevel();
      status.textContent = view === 'atlas' ? 'Atlas: rooms placed by how they connect.' : 'Chart: north is up, one square per room.';
    });
  }
}

main().catch((err) => {
  console.error(err);
  status.textContent = 'The map didn’t load. Refresh the page to try again.';
});
