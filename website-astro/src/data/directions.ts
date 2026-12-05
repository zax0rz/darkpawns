// Destinations on the Directions page. Only the choice of places and the notes
// are written by hand; every route, step count and warning is computed at build
// time by the route planner (src/lib/routes/planner.ts) over the world the
// server loads, so the page cannot drift from the game.

export type Destination = {
  name: string;
  /** The room you arrive in. */
  to: number;
  /** Start somewhere other than Market Square. */
  from?: number;
  levels?: string;
  note?: string;
};

export type DirectionsGroup = { label: string; level: number; destinations: Destination[] };

export const MARKET_SQUARE = 8046;

export const directions: DirectionsGroup[] = [
  {
    label: 'Cities',
    level: 30,
    destinations: [
      { name: 'Alaozar', to: 21257 },
      { name: 'Kir-Oshi', to: 18236 },
      { name: 'Haven', to: 12101 },
      { name: 'Xixieqi', to: 4800 },
    ],
  },
  {
    label: 'Newbie',
    level: 5,
    destinations: [
      { name: 'The Crystal Temple', levels: '1-3', to: 11725 },
      { name: "Kir Drax'in Zoo", levels: '1-10', to: 14501 },
      { name: "Kir Drax'in Slums", levels: '6-11', to: 7001, note: "Inside Kir Drax'in." },
      { name: 'The Ender Village', levels: '6-12', to: 18715 },
      { name: 'Troll Caverns', levels: '6-12', to: 19901 },
      { name: "Kir Drax'in Stadium", levels: '7-15', to: 10032 },
      { name: 'Cold Village (Monster Village)', levels: '9-12', to: 18601 },
    ],
  },
  {
    label: 'Mid-level',
    level: 20,
    destinations: [
      { name: 'Hell, Level 1', levels: '3-6', to: 9971 },
      { name: 'The Swamp', levels: '8-17', to: 12232 },
      { name: 'The Bhyroga Valley', levels: '9-20', to: 4201, note: 'Also reachable through the northwest Moongate.' },
      { name: "Ogre Emperor's Stronghold", levels: '12-20', to: 14302 },
      { name: 'Sea Cave Lagoon (Haven Lighthouse)', levels: '15-20', to: 15880 },
      { name: 'The Black Sands Desert', levels: '16-30', to: 4004, note: 'Arrives at the desert Moongate grove; the west Moongate also leads here.' },
      { name: "Shax'in (Brown Dragon)", levels: '16-30', to: 11513, note: 'Inside the Black Sands Desert.' },
    ],
  },
  {
    label: 'High-level',
    level: 30,
    destinations: [
      { name: "King Solomon's Mines", levels: '22-30', to: 12832 },
      { name: 'Glyndwr (Dirt Zone)', levels: '24-30', to: 3213 },
      { name: 'Amber / Forest Arden', levels: '25-30', to: 2712, note: 'Also reachable through the northeast Moongate.' },
      { name: 'Ruined Temple of Paphoset', levels: '25-30', to: 14120 },
      { name: 'The Grey Keep', levels: '26-30', to: 14402 },
      { name: 'Elemental Planes', levels: '27-30', to: 1395 },
      { name: "Ssyzyil's Island (Kuo-toa)", levels: 'High', to: 3591, from: 4800, note: 'From the Xixieqi docks.' },
    ],
  },
];
