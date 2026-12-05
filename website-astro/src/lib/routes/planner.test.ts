// The planner against the world the server loads (website/static/map/routes.json).
//
//   node --experimental-strip-types --test src/lib/routes/planner.test.ts

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { Planner, expand, speedwalk, type Abilities, type RoutesData } from './planner.ts';

const data = JSON.parse(readFileSync(new URL('../../../../website/static/map/routes.json', import.meta.url), 'utf8')) as RoutesData;
const planner = new Planner(data);
const MARKET = 8046;
const anyone: Abilities = { level: 30, waterwalk: true, breathe: false };
const walker: Abilities = { level: 30, waterwalk: false, breathe: false };

test('speedwalk round-trips', () => {
  assert.equal(speedwalk(expand('13s4wd')), '13s4wd');
  assert.equal(speedwalk(['n', 'n', 'e']), '2ne');
});

test('the Crystal Temple opens its door where the Directions page says', () => {
  const route = planner.plan(MARKET, 11725, walker)!;
  assert.deepEqual(route.commands, ['2n4en', 'open door north', 'n']);
});

test('Xixieqi is unreachable on foot without waterwalk', () => {
  assert.equal(planner.plan(MARKET, 4800, walker), null);
  const route = planner.plan(MARKET, 4800, anyone)!;
  assert.ok(route.warnings.some((w) => w.kind === 'water'));
});

test('no route ever enters a death trap', () => {
  const deaths = Object.entries(data.rooms).filter(([, r]) => r.f?.includes('death')).map(([v]) => Number(v));
  assert.ok(deaths.length > 0);
  for (const trap of deaths) assert.equal(planner.plan(MARKET, trap, anyone), null);
});

test('a closed door becomes an open command where it is', () => {
  const words = { n: 'north', e: 'east', s: 'south', w: 'west', u: 'up', d: 'down' } as const;
  let checked = 0;
  for (const [vnum, room] of Object.entries(data.rooms)) {
    for (const exit of room.x) {
      if (exit[2]?.state !== 1) continue;
      const route = planner.plan(Number(vnum), exit[1], anyone);
      if (!route || route.steps.length !== 1) continue;
      assert.deepEqual(route.commands, [`open ${exit[2].kw} ${words[exit[0]]}`, exit[0]]);
      assert.equal(route.speedwalk, null);
      checked++;
    }
  }
  assert.ok(checked > 100, `checked ${checked} doors`);
});

test('guild doorways only open to their class', () => {
  const guild = data.blocks.find((b) => b.kind === 'guild')!;
  const exit = data.rooms[guild.room].x.find((e) => e[0] === guild.dir)!;
  const other = planner.plan(guild.room, exit[1], { ...anyone, className: 'Nobody' });
  const member = planner.plan(guild.room, exit[1], { ...anyone, className: guild.except });
  assert.ok(member && member.steps.length === 1);
  assert.ok(!other || other.steps.length > 1);
});
