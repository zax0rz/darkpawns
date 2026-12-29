package wire

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Decode preserves legacy single-byte output when a frame isn't UTF-8.
func Decode(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteRune(rune(s[i]))
	}
	return b.String()
}

var colors = regexp.MustCompile("\x1b\\[[0-9;]{0,24}m")

func Plain(s string) string { return colors.ReplaceAllString(s, "") }

var action = regexp.MustCompile(`(?i)^(?:(?:n|s|e|w|u|d|north|south|east|west|up|down|l|look|score|sc|abils|abilities|eq|equipment|inventory|inv|i|practice|flee|rest|sit|stand|sleep|wake|save|quit|rent|group|exit|exits|consider|kick|bash|rescue|retreat|hp|who|time|weather|worth|gold|levels|skills|spells|list|recall)|wimpy(?: +[0-9]{1,5})?|(?:kill|hit|attack|fill|get|take|drop|wear|wield|hold|remove|eat|drink|buy|sell|open|close|unlock|lock|kick|bash|follow|rescue|consider|look) +[a-z0-9.]{1,24}(?: +[a-z0-9.]{1,24})?)$`)

// Action never falls back to the original input. Chat, aliases, unknown verbs,
// multi-command lines and editor input have no free-text representation.
func Action(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 96 || !action.MatchString(s) {
		return ""
	}
	return s
}

// Legacy captures and terminal frames have no trustworthy channel tag. Accept
// whole frames only if *every* nonempty line belongs to known game grammar.
// Do not split out apparent continuations from a tell, mail or board post.
// Combat verbs and sentence endings follow src/fight.c:900–975. Keep
// the rest of this grammar narrow. A prefix match can expose arbitrary
// trailing text from a board, editor preview or multi-line channel message.
var (
	gameLine = regexp.MustCompile("(?i)^(?:" +
		// An arbitrary actor and sentence can be an emote. Live combat
		// registers the actual rendered frame. Legacy text is much narrower.
		"(?:(?:a|an|the) [a-z-]+(?: [a-z-]+){0,4} (?:misses|scratches|hits|wounds|mauls|slashes|pierces|pounds|crushes|massacres|obliterates|bites|claws|stabs|whips|smashes|bludgeons|stings|chops|kicks|punches) you[.!]{1,2})|" +
		"You (?:miss|scratch|hit|wound|maul|slash|pierce|pound|crush|massacre|obliterate|bite|claw|stab|whip|smash|bludgeon|sting|chop|kick|punch) (?:a|an|the) [a-z-]+(?: [a-z-]+){0,4}[.!]{1,2}|" +
		"You (?:are carrying:|are using:|are fighting [a-z -]+\\.|are (?:standing|sitting|sleeping|resting)\\.|flee head over heels\\.|attempt to flee\\.|escape[!.]|can't go that way\\.|don't see that here\\.|do not see that here\\.|have been playing for [0-9]+ days and [0-9]+ hours\\.|have been blinded!|know of the following (?:skills|spells):|have (?:[0-9]+|no) practice sessions? remaining\\.)|" +
		"You (?:get|wear|wield|remove|stop using|put|drop|buy|drink|eat|receive|gain|need|now have|gently fill) [\\pL0-9 ,'-]{1,128}[.!]|" +
		"(?:Strength|Wisdom|Dexterity|Intelligence|Constitution|Charisma): +\\([a-z ]{1,32}\\)|" +
		"(?:\\[ *Exits: [a-z ]*\\]|Exits: [a-z ]+|[0-9]+H +[0-9]+M +[0-9]+V *>)|" +
		"They don't seem to be here\\.|You wimp out, and attempt to flee!|Your current wimp level is [0-9]+ hit points\\.|You're not using anything\\.|Your current ability scores:|You are dead!|You're dead!|PANIC!(?:  You couldn't escape!)?|Nothing\\.|Huh\\?!|No way!|Ouch!|That really did HURT!|You wish that your wounds would stop BLEEDING!|The Temple Square|Darkness)$")
	sensitive = regexp.MustCompile(`(?i)\b(tells?|whispers?|asks?|says?|gossips?|chats?|shouts?|auctions?|hollers?|grats|newbie|clan|group|password|passwd|passphrase|secret|mail|writes?|replies|pages?|emotes?)\b`)
)

func Output(s string) bool {
	if len(s) == 0 || len(s) > 16384 {
		return false
	}
	plain := Plain(s)
	if sensitive.MatchString(plain) || strings.ContainsAny(plain, "\x00\x1b") {
		return false
	}
	for line := range strings.SplitSeq(strings.ReplaceAll(plain, "\r", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" && !gameLine.MatchString(t) {
			return false
		}
	}
	return true
}
