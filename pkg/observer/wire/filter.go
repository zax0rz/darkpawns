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

var action = regexp.MustCompile(`(?i)^(?:(?:n|s|e|w|u|d|north|south|east|west|up|down|l|look|score|sc|abils|abilities|eq|equipment|inventory|inv|i|practice|flee|rest|sit|stand|sleep|wake|save|quit|rent|group|exits|consider|kick|bash|rescue|retreat|hp|who|time|weather|worth|gold|levels|skills|spells)|wimpy(?: +[0-9]{1,5})?|(?:kill|hit|attack|get|take|drop|wear|wield|hold|remove|eat|drink|buy|sell|open|close|unlock|lock|kick|bash|follow|rescue|consider|look) +[a-z0-9.]{1,24}(?: +[a-z0-9.]{1,24})?)$`)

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
var (
	gameLine  = regexp.MustCompile(`(?i)^(?:You (?:are carrying:|are using:|are fighting [a-z -]+\.|are (?:standing|sitting|sleeping|resting)\.|flee head over heels\.|attempt to flee\.|escape[!.]|can.t go that way\.|don.t see that here\.|do not see that here\.|have been playing for [0-9]+ days and [0-9]+ hours\.|get |wear |wield |remove |stop using |put |drop |buy |drink |eat |receive |gain |need |have been blinded!|know of the following |have [0-9]+ practice |have no practice )|(?:You|[a-z -]{1,48}) (?:miss(?:es)?|scratch(?:es)?|hit[s]?|wound[s]?|maul[s]?|slash(?:es)?|pierce[s]?|pound[s]?|crush(?:es)?|massacre[s]?|obliterate[s]?|barely |lightly |tickle[s]?|annihilate[s]?|die[s]?|is DEAD|arrives|leaves|flees|escapes)\b|(?:They don't seem to be here\.$|You wimp out, and attempt to flee!$|Your current wimp level is [0-9]+ hit points\.$|You're not using anything\.$|Hit points:|Experience:|Coins carried:|Kills:|Strength:|Wisdom:|Dexterity:|Intelligence:|Constitution:|Charisma:|Your current ability scores:|Num +Item +Encumbrance|\[ ?Exits:|Exits: |You are dead!|You.re dead!|You.re fighting|You.re standing|You.re sitting|PANIC!|Alas, |Nothing\.|Huh\?!|No way!|Ouch!|That really did HURT!|You wish that your wounds would stop BLEEDING!|The Temple Square$|Darkness|[0-9]+H +[0-9]+M +[0-9]+[VM] *>))`)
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
