// The arrival guide: what /play shows beside the game while someone signs in or
// makes a character. The server sends each question as plain text, so the guide
// recognizes the original wording (src/interpreter.c, nanny()). A question it
// doesn't know gets no guide, and the command line works as it always does.
//
// This file has no DOM, so its tests run in plain Node.

export type Step =
  | 'name' | 'confirm' | 'signin' | 'password' | 'retype' | 'color' | 'sex' | 'race' | 'class'
  | 'home' | 'scores' | 'notice' | 'menu' | 'story' | 'newpassword' | 'hut' | 'first' | 'offline';

export interface Choice {
  /** The answer the button types for the player. */
  send: string;
  label: string;
  detail?: string;
  /** Sent by the "More" button, which asks the game for its own description. */
  more?: string;
  main?: boolean;
}

export interface Guide {
  step: Step;
  /** Which of the eight questions a new character answers. */
  question?: number;
  heading: string;
  /** Trusted HTML, written here. Never put player or server text in it. */
  body: string[];
  /** Extra paragraphs for the desktop panel, where there is room. */
  aside?: string[];
  list?: Choice[];
  buttons?: Choice[];
  canHide?: boolean;
}

export const QUESTION_COUNT = 8;
export const PASSWORD_MIN = 3;
export const PASSWORD_MAX = 10;
/** Every new character starts in this room, then wakes in their home temple. */
export const START_ROOM = 8099;

const QUESTIONS: [Step, RegExp][] = [
  ['confirm', /Did I get that right, \S+ \(Y\/N\)\?$|Please type Yes or No:$/],
  ['password', /Give me a password for \S+:$/],
  ['retype', /Please retype password:$/],
  ['newpassword', /Enter a new password:$/],
  ['signin', /(?:^|\n)Password:$/],
  ['color', /Do you want ANSI color \(Y\/N\)\?$/],
  ['sex', /What is your sex(?: \(M\/F\))?\?$/i],
  ['race', /(?:^|\n)Race:$|What IS your race\?$/],
  ['class', /(?:^|\n)Class:$/],
  ['home', /(?:^|\n)Select:$/],
  ['scores', /to reroll:$|Select 'Y' or 'N':$/],
  ['notice', /\*\*\* PRESS RETURN:$/],
  ['menu', /Make your choice:$/],
  ['name', /By what name do you wish to be known\?$|(?:^|\n)Name:$|what IS it, then\?$/],
];

/** Which question a piece of server text ends on, or null. */
export function readQuestion(text: string): Step | null {
  const plain = text.replace(/\x1b\[[0-9;]*m/g, '').replace(/\r/g, '').trimEnd();
  return QUESTIONS.find(([, pattern]) => pattern.test(plain))?.[0] ?? null;
}

const RACES: Record<string, string> = {
  h: 'Human', e: 'Elven', d: 'Dwarven', k: 'Kenderkin', m: 'Minotaur', r: 'Rakshasan', s: 'Ssauran',
};
const CLASSES: Record<string, string> = {
  c: 'Cleric', t: 'Thief', w: 'Warrior', m: 'Magic-user', i: 'Psionic', n: 'Ninja',
};
const HOMES: Record<string, string> = { k: "Kir Drax'in", o: 'Kir-Oshi', a: 'Alaozar' };

// The two scores that get the best rolls: src/class.c, roll_real_abils().
const BEST_SCORES: Record<string, string> = {
  c: 'wisdom, then intelligence',
  t: 'dexterity, then strength',
  w: 'strength, then dexterity',
  m: 'intelligence, then wisdom',
  i: 'intelligence, then wisdom',
  n: 'dexterity, then strength',
};

const LABELS: Partial<Record<Step, string>> = {
  name: 'Character name',
  signin: 'Password',
  password: 'New password',
  retype: 'Password again',
  newpassword: 'New password',
  notice: 'Press Enter to go on',
  story: 'Press Enter to go on',
  offline: 'Not connected',
};

export class Arrival {
  step: Step | null = null;
  name = '';
  /** True once the game says this name is new, until the connection ends. */
  isNew = false;
  private race = '';
  private cls = '';
  private home = '';
  private answer = '';
  private notice = '';
  private seenMenu = false;
  private hidden = false;

  /** A new connection, or the end of one. */
  reset(step: Step | null) {
    this.step = step;
    this.name = this.race = this.cls = this.home = this.answer = this.notice = '';
    this.isNew = this.seenMenu = this.hidden = false;
  }

  /** What the player typed or pressed. Passwords must not be passed here. */
  answered(value: string) {
    this.answer = value.trim();
    // The story is printed with no question after it; Enter returns to the menu.
    if (this.step === 'menu' && this.answer.startsWith('3')) this.step = 'story';
  }

  /** Server text that waits for an answer. */
  asked(text: string): Step | null {
    const before = this.step;
    let step = readQuestion(text);
    // "Password:" is asked again after a bad new password, too.
    if (step === 'signin' && this.seenMenu) step = 'newpassword';
    else if (step === 'signin' && this.isNew) step = 'password';
    else if (step === 'retype' && this.seenMenu) step = 'newpassword';

    const key = this.answer.charAt(0).toLowerCase();
    if (step === 'name') {
      this.name = '';
      this.isNew = false;
    }
    if (before === 'name' && (step === 'confirm' || step === 'signin')) {
      this.name = this.answer.charAt(0).toUpperCase() + this.answer.slice(1);
    }
    if (step === 'password') this.isNew = true;
    if (before === 'race' && step === 'class') this.race = key;
    if (before === 'class' && step === 'home') this.cls = key;
    if (before === 'home' && step === 'scores') this.home = key;
    if (step === 'notice') this.notice = text;
    if (step === 'menu') this.seenMenu = true;
    this.answer = '';
    this.step = step;
    return step;
  }

  /** The player is standing in a room. */
  entered(room: number) {
    if (!this.isNew || this.hidden) this.step = null;
    else this.step = room === START_ROOM ? 'hut' : 'first';
  }

  hide() {
    this.hidden = true;
    this.step = null;
  }

  /** The command line's label while this question waits. */
  label(): string {
    return (this.step && LABELS[this.step]) || 'Your answer';
  }

  /** True while the game is taking a password with the original's limits. */
  choosingPassword(): boolean {
    return this.step === 'password' || this.step === 'retype' || this.step === 'newpassword';
  }

  /** The character so far, for the bar above the game. */
  summary(): { name: string; detail: string } {
    if (!this.name) return { name: 'Not signed in', detail: '' };
    if (!this.isNew) return { name: this.name, detail: this.step === 'signin' ? 'Signing in' : '' };
    const kind = [RACES[this.race], CLASSES[this.cls]?.toLowerCase()].filter(Boolean).join(' ');
    return { name: this.name, detail: ['New character', kind, HOMES[this.home]].filter(Boolean).join(' · ') };
  }

  guide(): Guide | null {
    switch (this.step) {
      case 'name':
        return {
          step: 'name',
          heading: 'Who are you?',
          body: [
            '<strong>New here?</strong> Make up a name for your character: 2 to 20 letters, no spaces or numbers.',
            "<strong>Been here before?</strong> Type your character's name.",
          ],
          aside: [
            'A new character answers eight short questions: name, password, color, sex, race, class, home town and ability scores. This panel explains each one.',
            '<a href="/docs/play/first-hour/">Your first hour</a> · <a href="/docs/play/connect-client/">Use another client</a>',
          ],
        };
      case 'confirm':
        return {
          step: 'confirm',
          question: 1,
          heading: 'Is the name right?',
          body: ["The game doesn't know this name yet. You'll type it every time you come back, so check the spelling."],
          buttons: [{ send: 'y', label: 'Yes, keep it', main: true }, { send: 'n', label: 'No, change it' }],
        };
      case 'signin':
        return {
          step: 'signin',
          heading: 'Welcome back',
          body: ['Type your password. <a href="/docs/support/cannot-connect/">Can\'t sign in?</a>'],
        };
      case 'password':
        return {
          step: 'password',
          question: 2,
          heading: 'Choose a password',
          body: [
            "3 to 10 characters, and not your character's name. The original game set that limit.",
            "Use one you don't use anywhere else, and write it down. There's no reset link.",
          ],
        };
      case 'retype':
        return {
          step: 'retype',
          question: 2,
          heading: 'Type it once more',
          body: ['The same password again, to catch typing mistakes.'],
        };
      case 'newpassword':
        return {
          step: 'newpassword',
          heading: 'Choose a new password',
          body: ["3 to 10 characters, and not your character's name. The game asks for it twice."],
        };
      case 'color':
        return {
          step: 'color',
          question: 3,
          heading: 'Do you want color?',
          body: ['Color sets names, exits and damage apart. Using a screen reader? Choose no. You can change it later with <code>color</code>.'],
          buttons: [{ send: 'y', label: 'Yes', main: true }, { send: 'n', label: 'No' }],
        };
      case 'sex':
        return {
          step: 'sex',
          question: 4,
          heading: "Your character's sex",
          body: [],
          buttons: [{ send: 'm', label: 'Male' }, { send: 'f', label: 'Female' }],
        };
      case 'race':
        return {
          step: 'race',
          question: 5,
          heading: 'Choose a race',
          body: ['Not sure? Humans do well anywhere.'],
          list: [
            { send: 'h', label: 'Human', detail: 'The most common race, and the only one that can be a ninja.', more: '?h' },
            { send: 'e', label: 'Elven', detail: 'Slim, agile forest folk who resist magick a little better.', more: '?e' },
            { send: 'd', label: 'Dwarven', detail: 'Stubborn mountain folk who resist magick a little better.', more: '?d' },
            { send: 'k', label: 'Kenderkin', detail: 'Small, fearless and curious. Excellent thieves.', more: '?k' },
            { send: 'm', label: 'Minotaur', detail: 'Huge, with the head of a bull. Seldom lost.', more: '?m' },
            { send: 'r', label: 'Rakshasan', detail: 'Tiger spirits in flesh, from the great deserts.', more: '?r' },
            { send: 's', label: 'Ssauran', detail: 'Clever lizard folk from the swamps.', more: '?s' },
          ],
        };
      case 'class':
        return {
          step: 'class',
          question: 6,
          heading: 'Choose a class',
          body: ['This decides how you fight. Not sure? Warrior is the plainest: hit things.'],
          list: [
            { send: 'c', label: 'Cleric', detail: 'Healers and warriors of the gods.' },
            { send: 't', label: 'Thief', detail: 'Stealth, lock-picking and backstabs.' },
            { send: 'w', label: 'Warrior', detail: 'Fierce, battle-trained fighters.' },
            { send: 'm', label: 'Magic-user', detail: 'Spell-casters.' },
            { send: 'i', label: 'Psionic', detail: 'Fighters with powers of the mind.' },
            ...(this.race === 'h' ? [{ send: 'n', label: 'Ninja', detail: 'Stealthy warriors with some magick. Humans only.' }] : []),
          ],
        };
      case 'home':
        return {
          step: 'home',
          question: 7,
          heading: 'Choose a home town',
          body: ['You start here, and <code>recall</code> brings you back.'],
          list: [
            { send: 'k', label: "Kir Drax'in", detail: 'The main city. The game suggests it for new players.' },
            { send: 'o', label: 'Kir-Oshi', detail: 'The port city.' },
            { send: 'a', label: 'Alaozar', detail: 'The holy city.' },
          ],
        };
      case 'scores': {
        const best = BEST_SCORES[this.cls];
        return {
          step: 'scores',
          question: 8,
          heading: 'Your ability scores',
          body: [
            `The game has already put your best rolls where your class needs them${best ? `: ${best}` : ''}. Roll again as often as you like.`,
          ],
          aside: ['From worst to best: terrible, awful, bad, poor, below average, average, decent, good, very good, excellent, superior.'],
          buttons: [{ send: 'y', label: 'Keep these', main: true }, { send: 'n', label: 'Roll again' }],
        };
      }
      case 'notice':
        return {
          step: 'notice',
          heading: this.isNew ? "You're made" : "You're signed in",
          // The 2008 message of the day sends people to a server that has gone.
          body: /beta is live at darkpawns\.com/.test(this.notice)
            ? ["This notice is kept from the original game. The other server it mentions is long gone, and you're in the right place."]
            : [],
          buttons: [{ send: '', label: 'Go on', main: true }],
        };
      case 'story':
        return {
          step: 'story',
          heading: 'The story so far',
          body: ['Go on when you have read it.'],
          buttons: [{ send: '', label: 'Go on', main: true }],
        };
      case 'menu':
        return {
          step: 'menu',
          heading: 'Ready?',
          body: [],
          buttons: [
            { send: '1', label: 'Enter the game', main: true },
            ...(this.isNew ? [{ send: '3', label: 'Read the story first' }] : []),
          ],
        };
      case 'hut':
        return {
          step: 'hut',
          heading: 'Your story starts',
          body: ["You can't save the village. Type anything, or wait a moment, and the story moves on."],
        };
      case 'first':
        return {
          step: 'first',
          heading: 'First things to try',
          body: [],
          aside: [
            'Stuck? Type <code>newbie</code> and your question to ask other players. <a href="/docs/play/first-hour/">Your first hour</a> has the walk to your first fight.',
          ],
          buttons: [
            { send: 'wear all', label: 'wear all', detail: 'put on your gear', main: true },
            { send: 'look', label: 'look', detail: 'see the room again' },
            { send: 'help newbie', label: 'help newbie', detail: "the game's own advice" },
          ],
          canHide: true,
        };
      case 'offline':
        return {
          step: 'offline',
          heading: 'Not connected',
          body: [],
          aside: ['Press Reconnect to try again. <a href="/docs/support/cannot-connect/">Can\'t connect or sign in?</a>'],
        };
      default:
        return null;
    }
  }
}
