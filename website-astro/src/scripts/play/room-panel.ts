import type { Dir, Room, RoutesData } from '../../lib/routes/planner';

export interface GMCPInfoRoom {
  num: number;
  name: string;
  area?: string;
  environment?: string;
  exits?: Record<string, number>;
}

const DIR_LABEL: Record<Dir, string> = {
  n: 'North',
  e: 'East',
  s: 'South',
  w: 'West',
  u: 'Up',
  d: 'Down',
};

const DIR_ORDER: Dir[] = ['n', 'e', 's', 'w', 'u', 'd'];

export interface RoomPanelOptions {
  root: HTMLElement;
  onMove: (dir: Dir) => void;
}

export class RoomPanel {
  private root: HTMLElement;
  private onMove: (dir: Dir) => void;
  private routes: RoutesData | null = null;
  private current: GMCPInfoRoom | null = null;
  private activeTooltipRoom: number | null = null;

  constructor(opts: RoomPanelOptions) {
    this.root = opts.root;
    this.onMove = opts.onMove;
  }

  setRoutes(data: RoutesData) {
    this.routes = data;
    if (this.current) this.render();
  }

  setRoom(room: GMCPInfoRoom | null) {
    this.current = room;
    this.activeTooltipRoom = null;
    this.render();
  }

  private render() {
    this.root.replaceChildren();
    const room = this.current;
    if (!room) return;

    const header = document.createElement('div');
    header.className = 'room-head';

    const title = document.createElement('h2');
    title.id = 'room-heading';
    title.className = 'room-title';
    title.textContent = room.name;

    const numLink = document.createElement('a');
    numLink.href = `/rooms/${room.num}/`;
    numLink.className = 'room-num-link';
    numLink.textContent = `Room ${room.num}`;

    header.append(title, numLink);
    this.root.append(header);

    const routeRoom = this.routes?.rooms[String(room.num)];
    const zoneId = routeRoom?.z;
    const zoneName = (zoneId !== undefined && this.routes?.zones[String(zoneId)]?.name) || room.area || '';
    const metaParts = [zoneName, room.environment].filter(Boolean);
    if (metaParts.length > 0) {
      const meta = document.createElement('p');
      meta.className = 'room-meta';
      meta.textContent = metaParts.join(' · ');
      this.root.append(meta);
    }

    const chart = this.buildChart(room.num, routeRoom);
    if (chart) {
      this.root.append(chart);
    }

    // Exits come strictly from Room.Info.exits (R4: never leak closed/hidden doors).
    const exits = room.exits || {};
    const visibleDirs = DIR_ORDER.filter((d) => typeof exits[d] === 'number');
    const exitsGroup = document.createElement('div');
    exitsGroup.className = 'room-exits';
    exitsGroup.setAttribute('role', 'group');
    exitsGroup.setAttribute('aria-label', 'Exits');

    if (visibleDirs.length === 0) {
      const none = document.createElement('p');
      none.className = 'room-no-exits';
      none.textContent = 'No visible exits.';
      exitsGroup.append(none);
    } else {
      for (const dir of visibleDirs) {
        const destVnum = exits[dir];
        const destName = this.routes?.rooms[String(destVnum)]?.n || '';
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'exit-btn';
        btn.setAttribute('aria-label', destName ? `Go ${DIR_LABEL[dir]} to ${destName}` : `Go ${DIR_LABEL[dir]}`);

        const dirEl = document.createElement('span');
        dirEl.className = 'exit-dir';
        dirEl.textContent = dir.toUpperCase();

        const nameEl = document.createElement('span');
        nameEl.className = 'exit-dest';
        nameEl.textContent = destName || DIR_LABEL[dir];

        btn.append(dirEl, nameEl);
        btn.addEventListener('click', () => this.onMove(dir));
        exitsGroup.append(btn);
      }
    }
    this.root.append(exitsGroup);

    const links = document.createElement('p');
    links.className = 'room-links';

    const mapLink = document.createElement('a');
    mapLink.href = `/map/?room=${room.num}`;
    mapLink.textContent = 'Open on the map';
    links.append(mapLink);

    if (zoneId !== undefined) {
      const zoneLink = document.createElement('a');
      zoneLink.href = `/zones/${zoneId}/`;
      zoneLink.textContent = zoneName ? `${zoneName} zone guide` : `Zone ${zoneId} guide`;
      links.append(zoneLink);
    }
    this.root.append(links);
  }

  private buildChart(centerVnum: number, centerRoom: Room | undefined): SVGSVGElement | null {
    if (!this.routes || !centerRoom?.p) return null;
    const [cx, cy, cz] = centerRoom.p;

    // BFS up to 2 steps on the same z-level along cardinal exits.
    const included = new Map<number, Room>();
    const queue: Array<[number, number]> = [[centerVnum, 0]];
    included.set(centerVnum, centerRoom);

    while (queue.length > 0) {
      const [vnum, depth] = queue.shift()!;
      if (depth >= 2) continue;
      const r = this.routes.rooms[String(vnum)];
      if (!r) continue;
      for (const exit of r.x) {
        const [dir, to] = exit;
        if (dir === 'u' || dir === 'd') continue;
        if (included.has(to)) continue;
        const next = this.routes.rooms[String(to)];
        if (!next?.p || next.p[2] !== cz) continue;
        included.set(to, next);
        queue.push([to, depth + 1]);
      }
    }

    const SVG_NS = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(SVG_NS, 'svg');
    svg.setAttribute('viewBox', '0 0 380 210');
    svg.setAttribute('width', '100%');
    svg.setAttribute('role', 'img');
    svg.setAttribute(
      'aria-label',
      `Local chart centered on ${centerRoom.n}; filled squares are shops.`,
    );
    svg.classList.add('room-chart');

    // Scale coordinates so 1 grid step = 44px, centered at (190, 105).
    const STEP = 44;
    const OX = 190;
    const OY = 105;
    const pos = (r: Room): [number, number] => {
      const [px, py] = r.p!;
      // routes.json p[1] increases southward (screen coordinates), so +py keeps North up.
      return [OX + (px - cx) * STEP, OY + (py - cy) * STEP];
    };

    // Draw edges first.
    const drawnEdges = new Set<string>();
    for (const [vnum, r] of included) {
      const [x1, y1] = pos(r);
      for (const exit of r.x) {
        const [dir, to] = exit;
        if (dir === 'u' || dir === 'd') continue;
        const target = included.get(to);
        if (!target) continue;
        const edgeKey = vnum < to ? `${vnum}-${to}` : `${to}-${vnum}`;
        if (drawnEdges.has(edgeKey)) continue;
        drawnEdges.add(edgeKey);
        const [x2, y2] = pos(target);
        const line = document.createElementNS(SVG_NS, 'line');
        line.setAttribute('x1', String(x1));
        line.setAttribute('y1', String(y1));
        line.setAttribute('x2', String(x2));
        line.setAttribute('y2', String(y2));
        line.classList.add('chart-edge');
        svg.append(line);
      }
    }

    // Tooltip group (rendered on top of squares).
    const tooltipG = document.createElementNS(SVG_NS, 'g');
    tooltipG.classList.add('chart-tooltip');
    tooltipG.setAttribute('hidden', '');
    const tooltipBg = document.createElementNS(SVG_NS, 'rect');
    tooltipBg.classList.add('chart-tooltip-bg');
    tooltipBg.setAttribute('height', '22');
    const tooltipText = document.createElementNS(SVG_NS, 'text');
    tooltipText.classList.add('chart-tooltip-text');
    tooltipG.append(tooltipBg, tooltipText);

    const showTooltip = (vnum: number, name: string, rx: number, ry: number, rectEl: SVGRectElement) => {
      this.activeTooltipRoom = vnum;
      svg.querySelectorAll('.chart-node.is-active').forEach((n) => n.classList.remove('is-active'));
      rectEl.classList.add('is-active');
      tooltipText.textContent = name;
      const approxWidth = Math.max(64, Math.min(240, name.length * 7.4 + 16));
      let tx = rx + 14;
      if (tx + approxWidth > 374) tx = Math.max(6, rx - 14 - approxWidth);
      const ty = Math.max(6, Math.min(182, ry - 11));
      tooltipBg.setAttribute('x', String(tx));
      tooltipBg.setAttribute('y', String(ty));
      tooltipBg.setAttribute('width', String(approxWidth));
      tooltipText.setAttribute('x', String(tx + 8));
      tooltipText.setAttribute('y', String(ty + 15));
      tooltipG.removeAttribute('hidden');
    };

    const hideTooltip = () => {
      this.activeTooltipRoom = null;
      svg.querySelectorAll('.chart-node.is-active').forEach((n) => n.classList.remove('is-active'));
      tooltipG.setAttribute('hidden', '');
    };

    // Draw room squares.
    for (const [vnum, r] of included) {
      const [x, y] = pos(r);
      const isCurrent = vnum === centerVnum;
      const isShop = Boolean(r.k && r.k.length > 0);
      const rect = document.createElementNS(SVG_NS, 'rect');
      rect.setAttribute('x', String(x - 8));
      rect.setAttribute('y', String(y - 8));
      rect.setAttribute('width', '16');
      rect.setAttribute('height', '16');
      rect.setAttribute('tabindex', '0');
      rect.setAttribute('role', 'button');
      rect.setAttribute('aria-label', isShop ? `${r.n} (shop)` : isCurrent ? `${r.n} (current room)` : r.n);
      rect.classList.add('chart-node');
      if (isCurrent) rect.classList.add('chart-node-current');
      else if (isShop) rect.classList.add('chart-node-shop');

      const title = document.createElementNS(SVG_NS, 'title');
      title.textContent = r.n;
      rect.append(title);

      rect.addEventListener('mouseenter', () => showTooltip(vnum, r.n, x, y, rect));
      rect.addEventListener('mouseleave', () => hideTooltip());
      rect.addEventListener('focus', () => showTooltip(vnum, r.n, x, y, rect));
      rect.addEventListener('blur', () => hideTooltip());
      rect.addEventListener('click', () => {
        if (this.activeTooltipRoom === vnum) hideTooltip();
        else showTooltip(vnum, r.n, x, y, rect);
      });

      svg.append(rect);
    }

    // Current-room halo and YOU label.
    const halo = document.createElementNS(SVG_NS, 'circle');
    halo.setAttribute('cx', String(OX));
    halo.setAttribute('cy', String(OY));
    halo.setAttribute('r', '14');
    halo.classList.add('chart-you-ring');
    svg.append(halo);

    const you = document.createElementNS(SVG_NS, 'text');
    you.setAttribute('x', String(OX + 18));
    you.setAttribute('y', String(OY - 14));
    you.classList.add('chart-you-label');
    you.textContent = 'YOU';
    svg.append(you);

    // North compass indicator.
    const north = document.createElementNS(SVG_NS, 'text');
    north.setAttribute('x', '366');
    north.setAttribute('y', '18');
    north.setAttribute('text-anchor', 'middle');
    north.classList.add('chart-north-label');
    north.textContent = 'N';
    svg.append(north);

    const northLine = document.createElementNS(SVG_NS, 'path');
    northLine.setAttribute('d', 'M366 22 L366 36');
    northLine.classList.add('chart-north-line');
    svg.append(northLine);

    svg.append(tooltipG);
    return svg;
  }
}
