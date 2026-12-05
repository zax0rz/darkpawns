// The route planner. Given routes.json (website/scripts/build_routes.py) and
// what a character can do, it finds the way between two rooms and says it the
// way a player types it: speedwalk runs, with door commands where the doors are.
//
// It runs in two places and must agree with itself in both: at build time,
// where it writes and checks the Directions page, and in the browser, on /map.
// It follows the server's movement rules exactly (see build_routes.py for the
// source of each); where it cannot know something, such as whether a door was
// opened since the last reset, it says so instead of guessing.

export type Dir = 'n' | 'e' | 's' | 'w' | 'u' | 'd';
export type Door = { kw: string; state: 0 | 1 | 2; key: number; pickproof: boolean };
export type Exit = [Dir, number] | [Dir, number, Door];
export type Room = { z: number; n: string; s: number; x: Exit[]; p?: [number, number, number]; f?: string[]; a?: [number, number, string][]; k?: string[] };
export type Block = { room: number; dir: Dir; kind: 'guild' | 'guard' | 'newbie'; except?: string; below?: number; note: string };
export type RoutesData = {
  rules: { movementLoss: number[]; boatSectors: number[]; breatheSectors: number[]; newbieLevel: number };
  zones: Record<string, { name: string; levels: [number, number] | null }>;
  rooms: Record<string, Room>;
  blocks: Block[];
};

export type Abilities = {
  /** Character level, 1-30. Used for the newbie gate and for danger. */
  level: number;
  /** Waterwalk, fly, or a boat item: deep water is passable. */
  waterwalk: boolean;
  /** Water breathing: underwater rooms do not drown you. */
  breathe: boolean;
  /** Class name as the guild table spells it (e.g. "Warrior"), if known. */
  className?: string;
  /** Key object vnums the character carries. */
  keys?: number[];
  /** Pick lock: a locked door that is not pickproof can be opened. */
  pick?: boolean;
  /** Riding: indoor rooms need a dismount first. */
  mounted?: boolean;
};

export type Style = 'shortest' | 'safest';

export type Step = { dir: Dir; from: number; to: number; door?: Door };
export type Leg = { zone: number; name: string; levels: [number, number] | null; walk: string; rooms: number };
export type Warning = { kind: 'water' | 'underwater' | 'aggressive' | 'tunnel' | 'indoors' | 'levels' | 'locked'; room: number; text: string };
export type Route = {
  from: number;
  to: number;
  steps: Step[];
  /** What to type, in order: speedwalk runs and door commands. */
  commands: string[];
  /** The whole route as one speedwalk, when it has no doors. */
  speedwalk: string | null;
  legs: Leg[];
  movement: number;
  warnings: Warning[];
};

const WORD: Record<Dir, string> = { n: 'north', e: 'east', s: 'south', w: 'west', u: 'up', d: 'down' };
const SAFE_PENALTY = 40; // steps a safe route will walk to avoid one dangerous room
const TURN_SCALE = 1000; // one step; a turn costs 1, so turns only break ties

export class Planner {
  readonly data: RoutesData;
  private rooms: Map<number, Room>;
  private blocked: Map<string, Block>;

  constructor(data: RoutesData) {
    this.data = data;
    this.rooms = new Map(Object.entries(data.rooms).map(([k, v]) => [Number(k), v]));
    this.blocked = new Map(data.blocks.map((b) => [`${b.room}${b.dir}`, b]));
  }

  room(vnum: number): Room | undefined {
    return this.rooms.get(vnum);
  }

  zoneOf(vnum: number) {
    const room = this.rooms.get(vnum);
    return room ? { id: room.z, ...this.data.zones[room.z] } : undefined;
  }

  /** Can this character take this exit at all? Mirrors the server's refusals. */
  private passable(from: number, exit: Exit, who: Abilities): boolean {
    const [dir, to, door] = exit;
    const dest = this.rooms.get(to);
    const src = this.rooms.get(from)!;
    if (!dest) return false;
    if (dest.f?.includes('death')) return false;
    const { boatSectors, breatheSectors, newbieLevel } = this.data.rules;
    if (!who.waterwalk && (boatSectors.includes(src.s) || boatSectors.includes(dest.s))) return false;
    if (!who.breathe && breatheSectors.includes(dest.s)) return false;
    if (door?.state === 2 && !who.keys?.includes(door.key) && !(who.pick && !door.pickproof)) return false;
    const block = this.blocked.get(`${from}${dir}`);
    if (block) {
      if (block.kind === 'guild' && block.except !== who.className) return false;
      if (block.kind === 'guard') return false;
      if (block.kind === 'newbie' && who.level >= (block.below ?? newbieLevel)) return false;
    }
    return true;
  }

  /** How dangerous a room is to this character: aggressive mobs above their level. */
  private danger(vnum: number, who: Abilities): number {
    const room = this.rooms.get(vnum);
    if (!room?.a) return 0;
    return room.a.some(([, lvl]) => lvl > who.level) ? 1 : 0;
  }

  /** The nearest way into a zone: the route to whichever of its rooms is closest. */
  planToZone(from: number, zone: number, who: Abilities, style: Style = 'shortest'): Route | null {
    const targets = new Set<number>();
    for (const [vnum, room] of this.rooms) if (room.z === zone) targets.add(vnum);
    return this.plan(from, targets, who, style);
  }

  plan(from: number, to: number | Set<number>, who: Abilities, style: Style = 'shortest'): Route | null {
    const targets = typeof to === 'number' ? new Set([to]) : to;
    if (!this.rooms.has(from) || ![...targets].some((t) => this.rooms.has(t))) return null;
    // Dijkstra over (room, direction arrived by). A step costs TURN_SCALE, so
    // the small turn charge only breaks ties: among routes of equal length the
    // planner prefers the one with fewer turns, which is the one a person can
    // type. A door or a dangerous room costs whole steps.
    const DIRS: Dir[] = ['n', 'e', 's', 'w', 'u', 'd'];
    const key = (room: number, dir: number) => room * 8 + dir;
    const start = key(from, 7);
    const dist = new Map<number, number>([[start, 0]]);
    const prev = new Map<number, [number, Step]>();
    const heap = new MinHeap();
    heap.push(0, start);
    let goal: number | undefined;
    while (heap.size) {
      const [d, state] = heap.pop()!;
      if (d > (dist.get(state) ?? Infinity)) continue;
      const cur = Math.floor(state / 8);
      const arrived = state % 8;
      if (targets.has(cur)) { goal = state; break; }
      for (const exit of this.rooms.get(cur)!.x) {
        if (!this.passable(cur, exit, who)) continue;
        const [dir, next, door] = exit;
        const di = DIRS.indexOf(dir);
        let cost = TURN_SCALE;
        if (arrived !== 7 && arrived !== di) cost += 1;
        if (door && door.state > 0) cost += door.state * TURN_SCALE;
        if (style === 'safest') cost += this.danger(next, who) * SAFE_PENALTY * TURN_SCALE;
        const nk = key(next, di);
        const nd = d + cost;
        if (nd < (dist.get(nk) ?? Infinity)) {
          dist.set(nk, nd);
          prev.set(nk, [state, { dir, from: cur, to: next, door }]);
          heap.push(nd, nk);
        }
      }
    }
    if (goal === undefined) return null;
    const steps: Step[] = [];
    for (let s = goal; s !== start;) { const [p, step] = prev.get(s)!; steps.unshift(step); s = p; }
    return this.describe(from, Math.floor(goal / 8), steps, who);
  }

  private describe(from: number, to: number, steps: Step[], who: Abilities): Route {
    const { movementLoss, boatSectors, breatheSectors } = this.data.rules;
    const commands: string[] = [];
    let run: Dir[] = [];
    const flush = () => { if (run.length) { commands.push(speedwalk(run)); run = []; } };
    let movement = 0;
    const warnings: Warning[] = [];
    const legs: Leg[] = [];
    let legDirs: Dir[] = [];
    let legZone = this.rooms.get(from)!.z;
    let legRooms = 0;
    const closeLeg = () => {
      const zone = this.data.zones[legZone];
      legs.push({ zone: legZone, name: zone?.name ?? `Zone ${legZone}`, levels: zone?.levels ?? null, walk: speedwalk(legDirs), rooms: legRooms });
    };
    const seenWarning = new Set<string>();
    const warn = (w: Warning) => { const key = `${w.kind}:${w.kind === 'levels' ? w.text : w.room}`; if (!seenWarning.has(key)) { seenWarning.add(key); warnings.push(w); } };

    for (const step of steps) {
      const src = this.rooms.get(step.from)!;
      const dest = this.rooms.get(step.to)!;
      if (step.door && step.door.state > 0) {
        flush();
        if (step.door.state === 2) warn({ kind: 'locked', room: step.from, text: `A locked ${step.door.kw} leads ${WORD[step.dir]} from ${src.n} (#${step.from}): ${who.keys?.includes(step.door.key) ? 'you carry its key' : 'pick the lock to pass'}.` });
        const target = `${step.door.kw} ${WORD[step.dir]}`;
        if (step.door.state === 2) commands.push(who.keys?.includes(step.door.key) ? `unlock ${target}` : `pick ${target}`);
        commands.push(`open ${target}`);
      }
      run.push(step.dir);
      movement += (movementLoss[src.s] + movementLoss[dest.s]) >> 1;
      if (dest.z !== legZone) { closeLeg(); legZone = dest.z; legDirs = []; legRooms = 0; }
      legDirs.push(step.dir);
      legRooms++;

      if (boatSectors.includes(dest.s)) warn({ kind: 'water', room: step.to, text: 'Crosses deep water: needs waterwalk, fly, or a boat.' });
      if (breatheSectors.includes(dest.s)) warn({ kind: 'underwater', room: step.to, text: 'Goes underwater: needs water breathing.' });
      if (dest.f?.includes('tunnel')) warn({ kind: 'tunnel', room: step.to, text: `${dest.n} fits one person at a time.` });
      if (who.mounted && dest.f?.includes('indoors')) warn({ kind: 'indoors', room: step.to, text: `Dismount before ${dest.n}: it is indoors.` });
      for (const [, lvl, name] of dest.a ?? []) {
        if (lvl > who.level) warn({ kind: 'aggressive', room: step.to, text: `${capitalize(name)} (level ${lvl}) attacks on sight in ${dest.n}.` });
      }
      const levels = this.data.zones[dest.z]?.levels;
      if (levels && levels[0] > who.level) warn({ kind: 'levels', room: step.to, text: `Passes through ${this.data.zones[dest.z].name}.` });
    }
    flush();
    closeLeg();
    const hasDoor = steps.some((s) => s.door && s.door.state > 0);
    return { from, to, steps, commands, speedwalk: hasDoor ? null : commands.join(''), legs, movement, warnings };
  }
}

class MinHeap {
  private items: [number, number][] = [];
  get size() { return this.items.length; }
  push(priority: number, value: number) {
    const a = this.items; a.push([priority, value]);
    for (let i = a.length - 1; i > 0;) { const p = (i - 1) >> 1; if (a[p][0] <= a[i][0]) break; [a[p], a[i]] = [a[i], a[p]]; i = p; }
  }
  pop(): [number, number] | undefined {
    const a = this.items; if (!a.length) return undefined;
    const top = a[0]; const last = a.pop()!;
    if (a.length) {
      a[0] = last;
      for (let i = 0; ;) {
        const l = 2 * i + 1, r = l + 1; let m = i;
        if (l < a.length && a[l][0] < a[m][0]) m = l;
        if (r < a.length && a[r][0] < a[m][0]) m = r;
        if (m === i) break; [a[m], a[i]] = [a[i], a[m]]; i = m;
      }
    }
    return top;
  }
}

/** n n n e d -> 3ned */
export function speedwalk(dirs: Dir[]): string {
  let out = '';
  for (let i = 0; i < dirs.length;) {
    let j = i;
    while (j < dirs.length && dirs[j] === dirs[i]) j++;
    out += (j - i > 1 ? String(j - i) : '') + dirs[i];
    i = j;
  }
  return out;
}

/** 3ned -> [n, n, n, e, d] */
export function expand(walk: string): Dir[] {
  const out: Dir[] = [];
  for (const [, n, d] of walk.matchAll(/(\d*)([nsewud])/g)) for (let i = 0; i < Number(n || 1); i++) out.push(d as Dir);
  return out;
}

function capitalize(s: string) { return s.charAt(0).toUpperCase() + s.slice(1); }
