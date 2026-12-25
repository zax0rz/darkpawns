import assert from 'node:assert/strict';
import test from 'node:test';
import { Arrival, QUESTION_COUNT, START_ROOM, readQuestion } from './arrival.ts';

// Server text recorded from a new character on a local v1.0.1 world.
const GREETING = '\r\n   As of 10-17-2008 there has been a pwipe.  Enjoy your new adventures!\r\n\r\n\r\n\r\nBy what name do you wish to be known? ';
const CONFIRM = 'Please remember to choose an appropriate fantasy-oriented name.\r\nDid I get that right, Morwenna (Y/N)? ';
const RACE = '\r\nChoose a race:\r\n  [H]uman        [E]lven\r\n\r\nRace: ';
const CLASS = '\r\nSelect a class:\r\n  Ps[i]onic    - Fighters endowed with the powers of the mind\r\nClass: ';
const HOME = "\r\nChoose your home town:\r\n  [K]ir Drax'in  - The Main City. New players should choose this.\r\n\r\nSelect: ";
const SCORES = "\r\nYour ability scores:\r\n  Str: decent\r\n\r\nPress 'Y' to keep these stats, and 'N' to reroll:";
const MOTD = '\r\n**** Dark Pawns 3.0 beta is live at darkpawns.com 4355\r\n**** So go there immediately, if not sooner.\r\n\r\n\n*** PRESS RETURN: ';
const MENU = '\n\r0) Exit from Dark Pawns.\n\r1) Enter the game.\r\n\r\n   Make your choice: ';

test('every question of the original sign-in is recognized, retries included', () => {
  for (const [step, text] of [
    ['name', GREETING], ['name', 'Invalid name, please try another.\r\nName: '], ['name', 'Okay, what IS it, then? '],
    ['confirm', CONFIRM], ['confirm', 'Please type Yes or No: '],
    ['password', 'New character.\r\nGive me a password for Morwenna: '],
    ['retype', '\r\nPlease retype password: '],
    ['signin', 'Password: '], ['signin', 'Wrong password.\r\nPassword: '],
    ['color', '\r\nDo you want ANSI color (Y/N)? '], ['color', 'Please answer Y or N.\r\nDo you want ANSI color (Y/N)? '],
    ['sex', 'What is your sex (M/F)? '], ['sex', 'That is not a sex..\r\nWhat IS your sex? '],
    ['race', RACE], ['race', 'That is not a race..\r\nWhat IS your race? '],
    ['class', CLASS], ['class', "\r\nThat's not a class.\r\nClass: "],
    ['home', HOME], ['home', 'Invalid choice!\r\nSelect: '],
    ['scores', SCORES], ['scores', "Invalid choice! Select 'Y' or 'N':"],
    ['notice', MOTD], ['menu', MENU],
  ] as const) assert.equal(readQuestion(text), step, JSON.stringify(text));
});

test('game text and unknown questions get no guide', () => {
  for (const text of [
    '', '\r\n\x1b[32m17\x1b[0mH 100M 83V > ', "Aiko says, 'Name:'", 'Your race is pretty much class independant',
    'Instructions: /s or @ to save, /h for more options.\r\n', '\r\nEnter your old password: ',
  ]) assert.equal(readQuestion(text), null, JSON.stringify(text));
});

function create(raceKey: string, classKey: string) {
  const a = new Arrival();
  a.reset(null);
  a.asked(GREETING);
  a.answered('Morwenna');
  a.asked(CONFIRM);
  a.answered('y');
  a.asked('New character.\r\nGive me a password for Morwenna: ');
  a.asked('\r\nPlease retype password: ');
  a.asked('\r\nDo you want ANSI color (Y/N)? ');
  a.answered('y');
  a.asked('What is your sex (M/F)? ');
  a.answered('f');
  a.asked(RACE);
  a.answered('?e');
  a.asked(RACE);
  assert.equal(a.summary().detail, 'New character', 'asking about a race does not choose it');
  a.answered(raceKey);
  a.asked(CLASS);
  a.answered(classKey);
  return a;
}

test('the bar fills in as a character is made', () => {
  const a = create('E', 'm');
  assert.equal(a.guide()?.list?.some((c) => c.label === 'Ninja'), false);
  a.asked(HOME);
  a.answered('k');
  a.asked(SCORES);
  assert.deepEqual(a.summary(), { name: 'Morwenna', detail: "New character · Elven magic-user · Kir Drax'in" });
  assert.match(a.guide()!.body[0], /intelligence, then wisdom/);
  assert.equal(a.guide()!.question, QUESTION_COUNT);
  a.answered('y');
  a.asked(MOTD);
  assert.match(a.guide()!.body[0], /right place/);
  a.asked(MENU);
  a.answered('3');
  assert.equal(a.step, 'story');
  assert.equal(a.label(), 'Press Enter to go on');
  a.answered('');
  a.asked(MENU);
  a.answered('1');
  assert.equal(a.step, 'menu');
  a.entered(START_ROOM);
  assert.equal(a.step, 'hut');
  a.entered(8162);
  assert.equal(a.step, 'first');
  a.hide();
  a.entered(8161);
  assert.equal(a.guide(), null);
});

test('only a human is offered the ninja class', () => {
  const a = create('h', 'x');
  a.asked("\r\nThat's not a class.\r\nClass: ");
  assert.equal(a.guide()?.list?.at(-1)?.label, 'Ninja');
});

test('a refused new password keeps the new-password guide', () => {
  const a = new Arrival();
  a.asked(GREETING);
  a.asked('New character.\r\nGive me a password for Morwenna: ');
  assert.equal(a.asked('\r\nIllegal password.\r\nPassword: '), 'password');
  assert.equal(a.asked("\r\nPasswords don't match... start over.\r\nPassword: "), 'password');
});

test('a returning player gets no beginner guide', () => {
  const a = new Arrival();
  a.asked(GREETING);
  a.answered('Aiko');
  a.asked('Password: ');
  assert.equal(a.choosingPassword(), false);
  assert.deepEqual(a.summary(), { name: 'Aiko', detail: 'Signing in' });
  a.asked('Welcome!\r\n\r\n\n*** PRESS RETURN: ');
  assert.deepEqual(a.guide()!.body, []);
  a.asked(MENU);
  a.entered(8004);
  assert.equal(a.guide(), null);
});
