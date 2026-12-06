import { Planner, type Abilities, type RoutesData } from '../../lib/routes/planner';

export interface DirectionsContext {
  roomVnum: number;
  roomName: string;
  level: number;
  className: string;
  charName: string;
  move: number;
}

export interface DirectionsPanelOptions {
  root: HTMLElement;
}

function normalizePlannerClass(className: string): string | undefined {
  if (!className) return undefined;
  const trimmed = className.trim();
  if (trimmed.toLowerCase() === 'magic user') return 'MageUser';
  return trimmed;
}

function readWaterwalkPref(charName: string): boolean {
  if (!charName) return false;
  try {
    return window.localStorage.getItem(`dp.play.waterwalk.${charName.toLowerCase()}`) === '1';
  } catch {
    return false;
  }
}

function saveWaterwalkPref(charName: string, on: boolean) {
  if (!charName) return;
  try {
    window.localStorage.setItem(`dp.play.waterwalk.${charName.toLowerCase()}`, on ? '1' : '0');
  } catch {
    // Storage unavailable; keep in-memory choice for this visit.
  }
}

export class DirectionsPanel {
  private root: HTMLElement;
  private planner: Planner | null = null;
  private zones: Array<{ id: number; name: string; levels: [number, number] | null }> = [];
  private ctx: DirectionsContext = {
    roomVnum: 0,
    roomName: '',
    level: 1,
    className: '',
    charName: '',
    move: 0,
  };

  private targetZoneId: number | null = null;
  private query = '';
  private waterwalk = false;
  private safest = false;
  private loadedPrefForChar = '';

  // DOM refs
  private inputEl!: HTMLInputElement;
  private suggestEl!: HTMLUListElement;
  private fromEl!: HTMLParagraphElement;
  private waterwalkBtn!: HTMLButtonElement;
  private safestBtn!: HTMLButtonElement;
  private outputEl!: HTMLElement;

  constructor(opts: DirectionsPanelOptions) {
    this.root = opts.root;
    this.buildShell();
  }

  setRoutes(data: RoutesData) {
    this.planner = new Planner(data);
    const zonesWithRooms = new Set(Object.values(data.rooms).map((r) => r.z));
    this.zones = Object.entries(data.zones)
      .map(([id, z]) => ({ id: Number(id), name: z.name, levels: z.levels }))
      .filter((z) => zonesWithRooms.has(z.id))
      .sort((a, b) => a.name.localeCompare(b.name));
    this.renderRoute();
  }

  updateContext(partial: Partial<DirectionsContext>) {
    Object.assign(this.ctx, partial);

    if (this.ctx.charName && this.ctx.charName !== this.loadedPrefForChar) {
      this.loadedPrefForChar = this.ctx.charName;
      this.waterwalk = readWaterwalkPref(this.ctx.charName);
      this.syncSwitches();
    }

    this.renderFromLine();
    this.renderRoute();
  }

  onRoomInfo(vnum: number, name: string) {
    this.updateContext({ roomVnum: vnum, roomName: name });
  }

  private buildShell() {
    this.root.replaceChildren();

    const field = document.createElement('div');
    field.className = 'dir-field';

    const label = document.createElement('label');
    label.htmlFor = 'directions-goto';
    label.className = 'dir-label';
    label.textContent = 'Go to';

    const combo = document.createElement('div');
    combo.className = 'dir-combo';

    this.inputEl = document.createElement('input');
    this.inputEl.id = 'directions-goto';
    this.inputEl.type = 'text';
    this.inputEl.className = 'dir-input';
    this.inputEl.placeholder = 'Zone name (e.g. Phantom Pirate Ship)';
    this.inputEl.autocomplete = 'off';
    this.inputEl.setAttribute('role', 'combobox');
    this.inputEl.setAttribute('aria-expanded', 'false');
    this.inputEl.setAttribute('aria-controls', 'directions-suggestions');
    this.inputEl.setAttribute('aria-autocomplete', 'list');

    this.suggestEl = document.createElement('ul');
    this.suggestEl.id = 'directions-suggestions';
    this.suggestEl.className = 'dir-suggestions';
    this.suggestEl.hidden = true;
    this.suggestEl.setAttribute('role', 'listbox');
    this.suggestEl.setAttribute('aria-label', 'Zone suggestions');

    this.inputEl.addEventListener('input', () => {
      this.query = this.inputEl.value;
      this.renderSuggestions();
    });
    this.inputEl.addEventListener('focus', () => {
      if (this.query.trim()) this.renderSuggestions();
    });
    this.inputEl.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') {
        const first = this.matchZones(this.query)[0];
        if (first) {
          e.preventDefault();
          this.selectZone(first.id, first.name);
        }
      } else if (e.key === 'Escape') {
        this.hideSuggestions();
      }
    });
    document.addEventListener('click', (e) => {
      if (!combo.contains(e.target as Node)) this.hideSuggestions();
    });

    combo.append(this.inputEl, this.suggestEl);
    field.append(label, combo);

    this.fromEl = document.createElement('p');
    this.fromEl.className = 'dir-from';

    const switches = document.createElement('div');
    switches.className = 'dir-switches';

    this.waterwalkBtn = this.makeSwitch('I have waterwalk', () => {
      this.waterwalk = !this.waterwalk;
      saveWaterwalkPref(this.ctx.charName, this.waterwalk);
      this.syncSwitches();
      this.renderRoute();
    });

    this.safestBtn = this.makeSwitch('Safest route', () => {
      this.safest = !this.safest;
      this.syncSwitches();
      this.renderRoute();
    });

    switches.append(this.waterwalkBtn, this.safestBtn);

    this.outputEl = document.createElement('div');
    this.outputEl.className = 'dir-output';

    this.root.append(field, this.fromEl, switches, this.outputEl);
    this.renderFromLine();
  }

  private makeSwitch(labelText: string, onToggle: () => void): HTMLButtonElement {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'dir-switch';
    btn.setAttribute('role', 'switch');
    btn.setAttribute('aria-checked', 'false');

    const track = document.createElement('span');
    track.className = 'switch-track';
    track.setAttribute('aria-hidden', 'true');
    const thumb = document.createElement('span');
    thumb.className = 'switch-thumb';
    track.append(thumb);

    const text = document.createElement('span');
    text.textContent = labelText;

    btn.append(track, text);
    btn.addEventListener('click', onToggle);
    return btn;
  }

  private syncSwitches() {
    this.waterwalkBtn.setAttribute('aria-checked', this.waterwalk ? 'true' : 'false');
    this.safestBtn.setAttribute('aria-checked', this.safest ? 'true' : 'false');
  }

  private matchZones(q: string) {
    const needle = q.trim().toLowerCase();
    if (!needle) return this.zones.slice(0, 8);
    const prefix = this.zones.filter((z) => z.name.toLowerCase().startsWith(needle));
    const sub = this.zones.filter(
      (z) => !z.name.toLowerCase().startsWith(needle) && z.name.toLowerCase().includes(needle),
    );
    return [...prefix, ...sub].slice(0, 8);
  }

  private renderSuggestions() {
    const matches = this.matchZones(this.query);
    this.suggestEl.replaceChildren();
    if (matches.length === 0) {
      this.hideSuggestions();
      return;
    }
    for (const z of matches) {
      const li = document.createElement('li');
      li.setAttribute('role', 'option');
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'dir-suggest-btn';
      btn.textContent = z.levels ? `${z.name} (Lvl ${z.levels[0]}-${z.levels[1]})` : z.name;
      btn.addEventListener('click', () => this.selectZone(z.id, z.name));
      li.append(btn);
      this.suggestEl.append(li);
    }
    this.suggestEl.hidden = false;
    this.inputEl.setAttribute('aria-expanded', 'true');
  }

  private hideSuggestions() {
    this.suggestEl.hidden = true;
    this.inputEl.setAttribute('aria-expanded', 'false');
  }

  private selectZone(id: number, name: string) {
    this.targetZoneId = id;
    this.query = name;
    this.inputEl.value = name;
    this.hideSuggestions();
    this.renderFromLine();
    this.renderRoute();
  }

  private renderFromLine() {
    if (!this.ctx.roomVnum) {
      this.fromEl.textContent = 'Log in to plan routes from where you stand.';
      return;
    }
    const targetZone = this.targetZoneId !== null && this.planner
      ? this.planner.data.zones[String(this.targetZoneId)]
      : null;
    const lvlSuffix = targetZone?.levels ? ` Level ${targetZone.levels[0]}-${targetZone.levels[1]}.` : '';
    const here = this.ctx.roomName || `Room #${this.ctx.roomVnum}`;
    this.fromEl.textContent = `From ${here}, where you are now.${lvlSuffix}`;
  }

  private currentAbilities(waterwalkOverride?: boolean): Abilities {
    return {
      level: this.ctx.level > 0 ? this.ctx.level : 1,
      waterwalk: waterwalkOverride ?? this.waterwalk,
      breathe: false,
      className: normalizePlannerClass(this.ctx.className),
    };
  }

  private renderRoute() {
    this.outputEl.replaceChildren();

    if (!this.planner) {
      const p = document.createElement('p');
      p.className = 'dir-empty';
      p.textContent = 'Loading world routes…';
      this.outputEl.append(p);
      return;
    }

    if (!this.ctx.roomVnum || this.targetZoneId === null) {
      const p = document.createElement('p');
      p.className = 'dir-empty';
      p.textContent = this.ctx.roomVnum
        ? 'Pick a destination zone to see steps, movement cost, and warnings.'
        : 'Once you enter the world, routes start from your current room.';
      this.outputEl.append(p);
      return;
    }

    const style = this.safest ? 'safest' : 'shortest';
    const who = this.currentAbilities();
    const route = this.planner.planToZone(this.ctx.roomVnum, this.targetZoneId, who, style);

    if (!route) {
      const p = document.createElement('p');
      p.className = 'dir-empty';
      p.textContent = 'No route found with your current settings.';
      this.outputEl.append(p);
      return;
    }

    if (route.steps.length === 0) {
      const p = document.createElement('p');
      p.className = 'dir-empty';
      p.textContent = 'You are already in that zone.';
      this.outputEl.append(p);
      return;
    }

    // Summary row: "42 steps" + "182 movement"
    const summary = document.createElement('div');
    summary.className = 'dir-summary';
    const stepsH = document.createElement('h3');
    stepsH.className = 'dir-steps';
    stepsH.textContent = `${route.steps.length} ${route.steps.length === 1 ? 'step' : 'steps'}`;
    const mvSpan = document.createElement('span');
    mvSpan.className = 'dir-move';
    mvSpan.textContent = `${route.movement} movement`;
    summary.append(stepsH, mvSpan);
    this.outputEl.append(summary);

    // Route commands (speedwalk, or speedwalk runs with plain-text door notes like "open door north")
    const code = document.createElement('code');
    code.className = 'dir-speedwalk';
    code.textContent = route.speedwalk ?? route.commands.join(' · ');
    this.outputEl.append(code);

    // Warnings in plain words
    const waterRooms = route.steps.filter((s) => {
      const dest = this.planner!.room(s.to);
      return dest && this.planner!.data.rules.boatSectors.includes(dest.s);
    }).length;

    if (waterRooms > 0) {
      const w = document.createElement('p');
      w.className = 'dir-warn dir-warn-danger';
      const strong = document.createElement('strong');
      strong.textContent = `Deep water for ${waterRooms} ${waterRooms === 1 ? 'room' : 'rooms'}.`;
      w.append(strong, document.createTextNode(' Needs waterwalk, fly or a boat the whole way.'));
      this.outputEl.append(w);
    }

    if (this.ctx.move > 0 && route.movement > this.ctx.move) {
      const w = document.createElement('p');
      w.className = 'dir-warn';
      const strong = document.createElement('strong');
      strong.textContent = `You have ${this.ctx.move} movement; this takes ${route.movement}.`;
      w.append(strong, document.createTextNode(' Rest along the way, or walk in stages.'));
      this.outputEl.append(w);
    }

    for (const warn of route.warnings) {
      if (warn.kind === 'water') continue;
      const w = document.createElement('p');
      w.className = warn.kind === 'aggressive' || warn.kind === 'locked' ? 'dir-warn dir-warn-danger' : 'dir-warn';
      w.textContent = warn.text;
      this.outputEl.append(w);
    }

    // Route by zone
    const legsList = document.createElement('ol');
    legsList.className = 'dir-legs';
    legsList.setAttribute('aria-label', 'Route by zone');
    for (const leg of route.legs) {
      if (!leg.walk) continue;
      const li = document.createElement('li');
      const name = document.createElement('span');
      name.textContent = leg.name;
      const walk = document.createElement('code');
      walk.textContent = leg.walk;
      li.append(name, walk);
      legsList.append(li);
    }
    this.outputEl.append(legsList);

    // Alternative when toggling waterwalk changes the route
    const alt = this.planner.planToZone(
      this.ctx.roomVnum,
      this.targetZoneId,
      this.currentAbilities(!this.waterwalk),
      style,
    );
    if (alt && alt.steps.length > 0 && (alt.steps.length !== route.steps.length || alt.movement !== route.movement)) {
      const altP = document.createElement('p');
      altP.className = 'dir-alt';
      const prefix = this.waterwalk ? 'Without waterwalk' : 'With waterwalk';
      const doors = alt.steps.filter((s) => s.door && s.door.state > 0).length;
      const doorNote = doors > 0 ? `, with ${doors} ${doors === 1 ? 'door' : 'doors'} to open` : '';
      altP.append(
        document.createTextNode(`${prefix}: ${alt.steps.length} steps (${alt.movement} movement)${doorNote}. `),
      );
      const showAlt = document.createElement('button');
      showAlt.type = 'button';
      showAlt.className = 'dir-alt-link';
      showAlt.textContent = 'Show that route';
      showAlt.addEventListener('click', () => {
        this.waterwalk = !this.waterwalk;
        saveWaterwalkPref(this.ctx.charName, this.waterwalk);
        this.syncSwitches();
        this.renderRoute();
      });
      altP.append(showAlt);
      this.outputEl.append(altP);
    }
  }
}
