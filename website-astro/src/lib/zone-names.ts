// Zone titles carry builder conventions: "(15-20) Orc Burrows (Arakon)",
// "(I) (X) (24-30) The Lakeshore Tavern (Oddity)", "(25-30+) Avian Temple (Darius)".
// Leading brackets are level ranges or flags; a trailing bracket names the builder.
// Sort bands: titled ranges sort by their level (0-50), zones whose range is
// inferred from their mobs (cities, hubs) after them, then Special, then Unrated.
export const LEVEL_INFERRED = 500;
export const LEVEL_SPECIAL = 900;
export const LEVEL_UNRATED = 999;
export function parseZoneMeta(rawName: string) {
  let s = rawName.trim();
  let levelLabel = '';
  let minLevel = LEVEL_UNRATED;
  for (;;) {
    const m = s.match(/^\(([^)]+)\)\s*/);
    if (!m) break;
    const token = m[1].trim();
    const range = token.match(/^(\d+)\s*-\s*(\d+\+?)$/);
    if (range) {
      levelLabel = `Lvl ${range[1]}-${range[2]}`;
      minLevel = parseInt(range[1], 10);
    } else if (token.toLowerCase() === 'all') {
      levelLabel = 'All Levels';
      minLevel = 0;
    } else if (token === '-N/A-') {
      levelLabel = 'Special';
      minLevel = LEVEL_SPECIAL;
    }
    s = s.slice(m[0].length);
  }
  let builder = '';
  const trailing = s.match(/\s*\(([^)]+)\)\s*$/);
  if (trailing) {
    builder = trailing[1].trim();
    s = s.slice(0, s.length - trailing[0].length).trim();
  }
  return { title: s || rawName, levelLabel, minLevel, builder };
}
