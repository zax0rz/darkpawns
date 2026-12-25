// Types for the shared MUD client. The module itself is plain ESM because the
// self-host splash serves it verbatim with no build step; this file exists so
// the two bundled hosts get a checked contract instead of `any`.

export interface MudPlayerState {
  health: number;
  maxHealth: number;
  mana: number;
  maxMana: number;
  move: number;
  maxMove: number;
  level: number;
  gold: number;
  name: string;
  race: string;
  className: string;
  /** Present once the player is in a room. */
  roomVnum?: number;
}

export interface MudOutFrame {
  text?: string;
  prompt?: boolean;
  entry?: boolean;
  secret?: boolean;
}

export type MudConnectionState = 'connected' | 'disconnected';

export interface MudClientOptions {
  /** An opened xterm Terminal. The host constructs it: the three surfaces run
   *  different xterm versions and mount differently. */
  terminal: {
    write(data: string): void;
    writeln(data: string): void;
    onData(handler: (data: string) => void): unknown;
    /** xterm's dimensions and resize event. When present, server output is
     *  held while the terminal is narrower than 20 columns (not yet fitted). */
    cols?: number;
    rows?: number;
    onResize?(handler: (size: { cols: number; rows: number }) => void): unknown;
  };
  /** Defaults to /ws on the current origin. */
  wsUrl?: string;
  /** Document queried for the optional panel elements. Defaults to `document`. */
  doc?: Document;
  /** Answer the name prompt with this character. The admin console already
   *  knows who is signed in; the server still asks for the password. Nothing
   *  else should set this. */
  autoLogin?: string;
  /** Opt-in: wrap over-wide lines in the browser when terminal width is below
   *  76 columns. Never alters what is sent to the server; leave false for
   *  oracle/headless drivers. */
  wrapNarrow?: boolean;
  /** Print "Connecting" and "Connected" lines in the terminal. Default true;
   *  hosts that show connection state themselves pass false. */
  announceConnection?: boolean;
  /** Connection state, for hosts that render their own indicator. */
  onStatus?(state: MudConnectionState): void;
  /** Player vitals and identity, for hosts that render their own status bar.
   *  Fires on `state`, `vars`, `Char.Vitals`, and `Char.Status` messages. */
  onPlayerState?(state: MudPlayerState): void;
  /** Out-of-band GMCP payloads (`Room.Info`, `Char.Vitals`, `Char.Status`,
   *  `Comm.Channel.Text`). When set, the host owns channel rendering. */
  onGMCP?(pkg: string, payload: unknown): void;
  /** Every rendered `out` frame (text, prompt, entry, secret). */
  onOut?(out: MudOutFrame): void;
}

export interface MudClient {
  /** Reset session state and open a new socket. */
  connect(): void;
  /** Close the socket without the reconnect notice. Hosts with a lifecycle —
   *  a React component, say — must call this on teardown or leak the socket. */
  disconnect(): void;
  /** Send one command line through the client's echo/secret-aware pipeline. */
  sendLine(line: string): void;
  /** True when the session is at an in-game command prompt. */
  isInGame(): boolean;
}

export function createMudClient(options: MudClientOptions): MudClient;

export function wrapNarrowOutput(text: string, cols: number): string;
export function reflowNarrowProse(text: string, cols: number): string;
export function compactNarrowGreeting(text: string, cols: number): string;

export function pct(cur: number, max: number): number;
export function hpColor(p: number): string;
export function manaColor(p: number): string;
export function moveColor(p: number): string;
