// The map's canvas. One renderer draws both views:
//   chart: the compass grid from routes.json (north up, one room per cell,
//          one level at a time), for getting somewhere;
//   atlas: every room placed by how it connects (world-graph.json), for
//          wandering.
// Colors come from the site's tokens, read once at mount, so the canvas and
// the stylesheet cannot disagree.
import type { Room, Route } from '../../lib/routes/planner.ts';

export type View = 'chart' | 'atlas';
type Point = [number, number];

const SECTOR_TOKEN = ['inside', 'city', 'field', 'forest', 'hills', 'mountain', 'water', 'deep-water', 'underwater', 'flying', 'desert', 'fire', 'earth', 'wind', 'deep-water', 'swamp'];

export type ChartOptions = {
  canvas: HTMLCanvasElement;
  rooms: Map<number, Room>;
  zoneNames: Map<number, { label: string; levels: string | null }>;
  atlas?: Map<number, Point>;
  onPick: (room: number) => void;
  onView: () => void;
};

export class Chart {
  view: View = 'chart';
  level = 0;
  private o: ChartOptions;
  private ctx: CanvasRenderingContext2D;
  private color: Record<string, string> = {};
  private terrain: string[] = [];
  private scale = 14; // px per cell
  private cx = 0; // world point at the canvas centre
  private cy = 0;
  private route: Route | null = null;
  private start: number | null = null;
  private end: number | null = null;
  private selected: number | null = null;
  private labels = new Map<string, { x: number; y: number; label: string; levels: string | null; n: number }[]>();
  private frame = 0;
  private pointers = new Map<number, Point>();
  private dragged = false;
  private pinch: { dist: number; scale: number } | null = null;

  constructor(o: ChartOptions) {
    this.o = o;
    this.ctx = o.canvas.getContext('2d')!;
    const css = getComputedStyle(document.documentElement);
    const token = (n: string) => css.getPropertyValue(n).trim();
    for (const n of ['paper', 'paper-deep', 'ink', 'ink-muted', 'accent', 'accent-deep']) this.color[n] = token(`--${n}`);
    this.terrain = SECTOR_TOKEN.map((n) => token(`--terrain-${n}`));
    this.bind();
    new ResizeObserver(() => this.draw()).observe(o.canvas);
  }

  // ---- what to show ---------------------------------------------------------
  setAtlas(atlas: Map<number, Point>) {
    this.o.atlas = atlas;
    this.labels.clear();
  }

  setView(view: View) {
    this.view = view;
    if (view === 'atlas') this.fit([...(this.o.atlas?.values() ?? [])]);
    else this.focusRoom(this.end ?? this.start ?? 8046, 14);
    this.draw();
  }

  setRoute(route: Route | null) {
    this.route = route;
    this.start = route?.from ?? this.start;
    this.end = route?.to ?? this.end;
    if (route) {
      const dest = this.o.rooms.get(route.to);
      if (dest?.p && this.view === 'chart') this.level = dest.p[2];
      const pts = [route.from, ...route.steps.map((s) => s.to)].map((r) => this.pos(r)).filter((p): p is Point => !!p);
      this.fit(pts);
    }
    this.draw();
  }

  setMarkers(start: number | null, end: number | null) {
    this.start = start;
    this.end = end;
    this.draw();
  }

  select(room: number | null) {
    this.selected = room;
    this.draw();
  }

  focusRoom(room: number, scale = 22) {
    const room_ = this.o.rooms.get(room);
    if (this.view === 'chart' && room_?.p) this.level = room_.p[2];
    const p = this.pos(room);
    if (!p) return;
    [this.cx, this.cy] = p;
    this.scale = this.view === 'atlas' ? Math.max(this.scale, 2) : scale;
    this.draw();
  }

  focusZone(zone: number) {
    const pts: Point[] = [];
    let best: Record<number, number> = {};
    for (const room of this.o.rooms.values()) if (room.z === zone && room.p) best[room.p[2]] = (best[room.p[2]] ?? 0) + 1;
    const level = Number(Object.entries(best).sort((a, b) => b[1] - a[1])[0]?.[0] ?? 0);
    if (this.view === 'chart') this.level = level;
    for (const [vnum, room] of this.o.rooms) if (room.z === zone && (this.view === 'atlas' || room.p?.[2] === level)) { const p = this.pos(vnum); if (p) pts.push(p); }
    this.fit(pts);
  }

  zoomBy(factor: number) {
    this.scale = this.clampScale(this.scale * factor);
    this.draw();
  }

  stepLevel(delta: number) {
    this.level += delta;
    this.o.onView();
    this.draw();
  }

  levelsHere(): number[] {
    const set = new Set<number>();
    const half = this.halfExtent();
    for (const room of this.o.rooms.values()) {
      if (!room.p) continue;
      if (Math.abs(room.p[0] - this.cx) < half[0] && Math.abs(room.p[1] - this.cy) < half[1]) set.add(room.p[2]);
    }
    return [...set].sort((a, b) => a - b);
  }

  // ---- geometry ---------------------------------------------------------------
  private pos(vnum: number): Point | undefined {
    if (this.view === 'atlas') return this.o.atlas?.get(vnum);
    const p = this.o.rooms.get(vnum)?.p;
    return p ? [p[0], p[1]] : undefined;
  }

  private clampScale(s: number) {
    return this.view === 'atlas' ? Math.min(12, Math.max(0.15, s)) : Math.min(48, Math.max(2, s));
  }

  private halfExtent(): Point {
    const r = this.o.canvas.getBoundingClientRect();
    return [r.width / 2 / this.scale, r.height / 2 / this.scale];
  }

  private fit(points: Point[]) {
    if (!points.length) return;
    const xs = points.map((p) => p[0]);
    const ys = points.map((p) => p[1]);
    const [x0, x1, y0, y1] = [Math.min(...xs), Math.max(...xs), Math.min(...ys), Math.max(...ys)];
    const r = this.o.canvas.getBoundingClientRect();
    this.cx = (x0 + x1) / 2;
    this.cy = (y0 + y1) / 2;
    const pad = this.view === 'atlas' ? 1.15 : 1.4;
    this.scale = this.clampScale(Math.min(r.width / ((x1 - x0 + 2) * pad), r.height / ((y1 - y0 + 2) * pad)));
    this.o.onView();
  }

  private toScreen(p: Point): Point {
    const r = this.o.canvas.getBoundingClientRect();
    return [(p[0] - this.cx) * this.scale + r.width / 2, (p[1] - this.cy) * this.scale + r.height / 2];
  }

  private toWorld(x: number, y: number): Point {
    const r = this.o.canvas.getBoundingClientRect();
    return [(x - r.width / 2) / this.scale + this.cx, (y - r.height / 2) / this.scale + this.cy];
  }

  // ---- input ------------------------------------------------------------------
  private bind() {
    const c = this.o.canvas;
    c.addEventListener('pointerdown', (e) => {
      c.setPointerCapture(e.pointerId);
      this.pointers.set(e.pointerId, [e.offsetX, e.offsetY]);
      this.dragged = false;
      if (this.pointers.size === 2) {
        const [a, b] = [...this.pointers.values()];
        this.pinch = { dist: Math.hypot(a[0] - b[0], a[1] - b[1]), scale: this.scale };
      }
    });
    c.addEventListener('pointermove', (e) => {
      const last = this.pointers.get(e.pointerId);
      if (!last) return;
      const now: Point = [e.offsetX, e.offsetY];
      this.pointers.set(e.pointerId, now);
      if (this.pointers.size === 2 && this.pinch) {
        const [a, b] = [...this.pointers.values()];
        this.scale = this.clampScale(this.pinch.scale * Math.hypot(a[0] - b[0], a[1] - b[1]) / this.pinch.dist);
        this.dragged = true;
      } else if (this.pointers.size === 1) {
        const dx = now[0] - last[0];
        const dy = now[1] - last[1];
        if (Math.abs(dx) + Math.abs(dy) > 0) this.dragged ||= Math.abs(dx) + Math.abs(dy) > 2;
        this.cx -= dx / this.scale;
        this.cy -= dy / this.scale;
      }
      this.draw();
    });
    const end = (e: PointerEvent) => {
      const wasDrag = this.dragged;
      this.pointers.delete(e.pointerId);
      if (this.pointers.size < 2) this.pinch = null;
      if (!wasDrag && e.type === 'pointerup') this.pick(e.offsetX, e.offsetY);
      if (wasDrag) this.o.onView();
    };
    c.addEventListener('pointerup', end);
    c.addEventListener('pointercancel', end);
    c.addEventListener('wheel', (e) => {
      e.preventDefault();
      const before = this.toWorld(e.offsetX, e.offsetY);
      this.scale = this.clampScale(this.scale * Math.exp(-e.deltaY * 0.0015));
      const after = this.toWorld(e.offsetX, e.offsetY);
      this.cx += before[0] - after[0];
      this.cy += before[1] - after[1];
      this.draw();
    }, { passive: false });
  }

  private pick(x: number, y: number) {
    const [wx, wy] = this.toWorld(x, y);
    let best: number | null = null;
    let bestD = this.view === 'atlas' ? (8 / this.scale) ** 2 : 0.6 ** 2;
    for (const [vnum, room] of this.o.rooms) {
      if (this.view === 'chart' && room.p?.[2] !== this.level) continue;
      const p = this.pos(vnum);
      if (!p) continue;
      const d = (p[0] - wx) ** 2 + (p[1] - wy) ** 2;
      if (d < bestD) { bestD = d; best = vnum; }
    }
    if (best !== null) this.o.onPick(best);
  }

  // ---- drawing ----------------------------------------------------------------
  draw() {
    cancelAnimationFrame(this.frame);
    this.frame = requestAnimationFrame(() => this.paint());
  }

  private paint() {
    const c = this.o.canvas;
    const dpr = window.devicePixelRatio || 1;
    const { width, height } = c.getBoundingClientRect();
    if (c.width !== Math.round(width * dpr) || c.height !== Math.round(height * dpr)) {
      c.width = Math.round(width * dpr);
      c.height = Math.round(height * dpr);
    }
    const g = this.ctx;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.fillStyle = this.color['paper-deep'];
    g.fillRect(0, 0, width, height);
    if (this.view === 'chart') this.paintChart(g, width, height);
    else this.paintAtlas(g, width, height);
    this.paintRoute(g);
    this.paintMarkers(g);
  }

  private visible(p: Point, w: number, h: number, pad = 20) {
    const [x, y] = this.toScreen(p);
    return x > -pad && y > -pad && x < w + pad && y < h + pad;
  }

  private paintChart(g: CanvasRenderingContext2D, w: number, h: number) {
    const s = this.scale;
    // One room per cell: where the game's geometry puts two rooms in the same
    // cell, the first one walked to is drawn, so colors do not stack.
    const here: [number, Room, Point][] = [];
    const cells = new Set<string>();
    for (const [vnum, room] of this.o.rooms) {
      if (!room.p || room.p[2] !== this.level) continue;
      const key = `${room.p[0]},${room.p[1]}`;
      if (cells.has(key)) continue;
      cells.add(key);
      const p: Point = [room.p[0], room.p[1]];
      if (this.visible(p, w, h)) here.push([vnum, room, p]);
    }
    // terrain fields
    for (const [, room, p] of here) {
      const [x, y] = this.toScreen(p);
      g.globalAlpha = 0.32;
      g.fillStyle = this.terrain[room.s] || this.color['ink-muted'];
      g.fillRect(x - s / 2, y - s / 2, s, s);
    }
    g.globalAlpha = 1;
    // exits that are one cell long; longer ones are left as gaps
    if (s >= 5) {
      g.strokeStyle = this.color['ink-muted'];
      g.globalAlpha = 0.55;
      g.lineWidth = 1;
      g.beginPath();
      for (const [, room, p] of here) {
        for (const [, to] of room.x) {
          const t = this.o.rooms.get(to)?.p;
          if (!t || t[2] !== this.level || Math.abs(t[0] - p[0]) + Math.abs(t[1] - p[1]) !== 1) continue;
          const [x1, y1] = this.toScreen(p);
          const [x2, y2] = this.toScreen([t[0], t[1]]);
          g.moveTo(x1, y1);
          g.lineTo(x2, y2);
        }
      }
      g.stroke();
      g.globalAlpha = 1;
    }
    // room dots, and a mark for stairs to other levels
    const r = Math.max(1, Math.min(3.2, s / 7));
    g.fillStyle = this.color.ink;
    for (const [, room, p] of here) {
      const [x, y] = this.toScreen(p);
      g.beginPath();
      g.arc(x, y, r, 0, Math.PI * 2);
      g.fill();
      if (s >= 16 && room.x.some(([d]) => d === 'u' || d === 'd')) {
        g.strokeStyle = this.color.ink;
        g.lineWidth = 1;
        g.strokeRect(x - s * 0.32, y - s * 0.32, s * 0.64, s * 0.64);
      }
    }
    if (s >= 3) this.paintLabels(g, w, h);
  }

  private paintAtlas(g: CanvasRenderingContext2D, w: number, h: number) {
    const atlas = this.o.atlas;
    if (!atlas) return;
    g.strokeStyle = this.color.ink;
    g.lineWidth = 0.6;
    g.globalAlpha = 0.18;
    g.beginPath();
    for (const [vnum, room] of this.o.rooms) {
      const p = atlas.get(vnum);
      if (!p) continue;
      for (const [, to] of room.x) {
        if (to < vnum) continue;
        const q = atlas.get(to);
        if (!q) continue;
        if (!this.visible(p, w, h, 200) && !this.visible(q, w, h, 200)) continue;
        const [x1, y1] = this.toScreen(p);
        const [x2, y2] = this.toScreen(q);
        g.moveTo(x1, y1);
        g.lineTo(x2, y2);
      }
    }
    g.stroke();
    g.globalAlpha = 1;
    const r = Math.max(1.2, Math.min(4, this.scale * 1.6));
    for (const [vnum, room] of this.o.rooms) {
      const p = atlas.get(vnum);
      if (!p || !this.visible(p, w, h)) continue;
      const [x, y] = this.toScreen(p);
      g.fillStyle = this.terrain[room.s] || this.color.ink;
      g.beginPath();
      g.arc(x, y, r, 0, Math.PI * 2);
      g.fill();
    }
    this.paintLabels(g, w, h);
  }

  private zoneLabels() {
    const key = `${this.view}:${this.level}`;
    let list = this.labels.get(key);
    if (list) return list;
    const acc = new Map<number, { x: number; y: number; n: number }>();
    for (const [vnum, room] of this.o.rooms) {
      if (this.view === 'chart' && room.p?.[2] !== this.level) continue;
      const p = this.pos(vnum);
      if (!p) continue;
      const a = acc.get(room.z) ?? { x: 0, y: 0, n: 0 };
      a.x += p[0]; a.y += p[1]; a.n++;
      acc.set(room.z, a);
    }
    list = [...acc].filter(([, a]) => a.n >= 8).map(([z, a]) => {
      const name = this.o.zoneNames.get(z);
      return { x: a.x / a.n, y: a.y / a.n, label: name?.label ?? `Zone ${z}`, levels: name?.levels ?? null, n: a.n };
    }).sort((a, b) => b.n - a.n);
    this.labels.set(key, list);
    return list;
  }

  private paintLabels(g: CanvasRenderingContext2D, w: number, h: number) {
    const boxes: [number, number, number, number][] = [];
    const minRooms = this.view === 'atlas' ? (this.scale < 1 ? 90 : 30) : this.scale < 10 ? 60 : this.scale < 18 ? 25 : 8;
    const most = this.view === 'atlas' ? 14 : this.scale < 10 ? 10 : 24;
    for (const z of this.zoneLabels()) {
      if (boxes.length >= most) break;
      if (z.n < minRooms) continue;
      const [x, y] = this.toScreen([z.x, z.y]);
      if (x < 0 || y < 0 || x > w || y > h) continue;
      g.font = "400 13px 'DM Serif Display', Georgia, serif";
      const text = z.label.toUpperCase();
      const tw = g.measureText(text).width + 14;
      const th = z.levels ? 32 : 20;
      const box: [number, number, number, number] = [x - tw / 2, y - th / 2, tw, th];
      const pad = 12;
      if (boxes.some((b) => b[0] - pad < box[0] + box[2] && box[0] < b[0] + b[2] + pad && b[1] - pad < box[1] + box[3] && box[1] < b[1] + b[3] + pad)) continue;
      boxes.push(box);
      g.globalAlpha = 0.88;
      g.fillStyle = this.color.paper;
      g.fillRect(...box);
      g.globalAlpha = 0.4;
      g.strokeStyle = this.color.ink;
      g.lineWidth = 1;
      g.strokeRect(box[0] + 0.5, box[1] + 0.5, box[2] - 1, box[3] - 1);
      g.globalAlpha = 1;
      g.fillStyle = this.color.ink;
      g.textAlign = 'center';
      g.textBaseline = 'middle';
      g.letterSpacing = '1px';
      g.fillText(text, x, z.levels ? y - 6 : y);
      g.letterSpacing = '0px';
      if (z.levels) {
        g.font = "400 11px 'JetBrains Mono', monospace";
        g.fillStyle = this.color['ink-muted'];
        g.fillText(z.levels, x, y + 8);
      }
    }
  }

  private paintRoute(g: CanvasRenderingContext2D) {
    const route = this.route;
    if (!route) return;
    const pts = [route.from, ...route.steps.map((s) => s.to)];
    g.lineCap = 'round';
    g.lineJoin = 'round';
    for (let i = 1; i < pts.length; i++) {
      const a = this.o.rooms.get(pts[i - 1])!;
      const b = this.o.rooms.get(pts[i])!;
      const pa = this.pos(pts[i - 1]);
      const pb = this.pos(pts[i]);
      if (!pa || !pb) continue;
      const onLevel = this.view === 'atlas' || (a.p?.[2] === this.level && b.p?.[2] === this.level);
      const adjacent = this.view === 'atlas' || (Math.abs(pa[0] - pb[0]) + Math.abs(pa[1] - pb[1]) <= 1);
      const [x1, y1] = this.toScreen(pa);
      const [x2, y2] = this.toScreen(pb);
      g.strokeStyle = this.color.accent;
      g.globalAlpha = onLevel ? 1 : 0.35;
      g.lineWidth = onLevel ? Math.max(3, Math.min(6, this.scale / 4)) : 2;
      g.setLineDash(adjacent ? [] : [4, 5]);
      g.beginPath();
      g.moveTo(x1, y1);
      g.lineTo(x2, y2);
      g.stroke();
    }
    g.setLineDash([]);
    g.globalAlpha = 1;
    // doors on the route
    for (const step of route.steps) {
      if (!step.door || step.door.state === 0) continue;
      const p = this.pos(step.from);
      if (!p) continue;
      const [x, y] = this.toScreen(p);
      g.fillStyle = this.color.paper;
      g.strokeStyle = this.color.ink;
      g.lineWidth = 2;
      g.fillRect(x - 6, y - 6, 12, 12);
      g.strokeRect(x - 6, y - 6, 12, 12);
      g.fillStyle = this.color.ink;
      g.fillRect(x - 1, y - 4, 2, 8);
    }
  }

  private paintMarkers(g: CanvasRenderingContext2D) {
    const mark = (vnum: number | null, kind: 'start' | 'end' | 'selected') => {
      if (vnum === null) return;
      const room = this.o.rooms.get(vnum);
      const p = this.pos(vnum);
      if (!p || !room) return;
      const faded = this.view === 'chart' && room.p?.[2] !== this.level;
      const [x, y] = this.toScreen(p);
      g.globalAlpha = faded ? 0.4 : 1;
      g.lineWidth = 3;
      g.strokeStyle = this.color.ink;
      if (kind === 'start') {
        g.fillStyle = this.color.paper;
        g.beginPath(); g.arc(x, y, 8, 0, Math.PI * 2); g.fill(); g.stroke();
      } else if (kind === 'end') {
        g.fillStyle = this.color.accent;
        g.fillRect(x - 8, y - 8, 16, 16);
        g.lineWidth = 2;
        g.strokeRect(x - 8, y - 8, 16, 16);
      } else {
        g.beginPath(); g.arc(x, y, 12, 0, Math.PI * 2); g.stroke();
      }
      g.globalAlpha = 1;
    };
    mark(this.selected, 'selected');
    mark(this.start, 'start');
    mark(this.end, 'end');
  }
}
