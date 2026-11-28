package session

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/game"
)

// Communication command handlers.
// Source: src/act.comm.c — tell, reply, shout, gossip, emote, say, write, page, afk, ignore

// ---------------------------------------------------------------------------
// Tell / Reply
// ---------------------------------------------------------------------------

// cmdTell sends a private message to another player.
// Source: act.comm.c do_tell() lines 901-931, perform_tell()
// escapeTypedDollars mirrors C's process_input doubling (src/comm.c:1968-1977):
// every $ in typed player input becomes $$ before any command sees it, so
// text that reaches act() prints typed $-codes literally (act's $$ rule
// collapses them back, src/comm.c:2406-2457; the input-layer rationale is
// documented at src/interpreter.c:1192-1200). Apply it only to text that
// came from a live descriptor — mobprog/script text never passes through
// C's input doubling.
func escapeTypedDollars(s string) string {
	return strings.ReplaceAll(s, "$", "$$")
}

func cmdTell(s *Session, args []string) error {
	argument := strings.Join(args, " ")
	if len(args) >= 2 {
		argument = args[0] + " " + sanitizeMessage(strings.Join(args[1:], " "))
	}
	s.manager.world.DoTell(s.player, escapeTypedDollars(argument))
	return nil
}

// cmdTellText preserves the raw argument remainder (do_tell half_chops the
// target, then prints the rest verbatim; src/act.comm.c:901-931).
func cmdTellText(s *Session, argument string) error {
	target, message := splitCommunicationTarget(argument)
	arg := target
	if arg != "" && message != "" {
		arg = target + " " + sanitizeMessage(message)
	}
	s.manager.world.DoTell(s.player, escapeTypedDollars(arg))
	return nil
}

// cmdReply replies to the last person who told you.
// Source: act.comm.c do_reply() lines 934-975
func cmdReply(s *Session, args []string) error {
	if len(args) > 0 {
		s.manager.world.DoReply(s.player, escapeTypedDollars(sanitizeMessage(strings.Join(args, " "))))
		return nil
	}
	s.manager.world.DoReply(s.player, "")
	return nil
}

// cmdReplyText preserves the raw argument (do_reply skip_spaces the
// remainder, then perform_tell prints it verbatim; src/act.comm.c:934-975).
func cmdReplyText(s *Session, argument string) error {
	s.manager.world.DoReply(s.player, escapeTypedDollars(sanitizeMessage(argument)))
	return nil
}

// ---------------------------------------------------------------------------
// Shout / Gossip
// ---------------------------------------------------------------------------

// cmdChannel sends a message through one of the generic communication
// channels. The world layer owns each channel's C-specific gates and fanout;
// this command seam only preserves the shared sanitize path.
func cmdChannel(s *Session, args []string, channel string) error {
	return cmdChannelText(s, strings.Join(args, " "), channel)
}

// cmdChannelText sends a message through one channel preserving the raw
// argument bytes (do_gen_comm prints it verbatim; src/act.comm.c:1146).
func cmdChannelText(s *Session, argument string, channel string) error {
	message := escapeTypedDollars(sanitizeMessage(argument))
	s.manager.world.DoChannel(s.player, message, channel)
	return nil
}

// cmdShout broadcasts a message to all players in the same zone.
// Source: act.comm.c do_gen_comm() SCMD_SHOUT lines 1286-1289
// Original: zone-scoped; receivers must be POS_RESTING or higher.
func cmdShout(s *Session, args []string) error { return cmdChannel(s, args, "shout") }

// cmdGossip broadcasts a message to everyone online.
// Source: act.comm.c do_gen_comm() SCMD_GOSSIP lines 1286+
func cmdGossip(s *Session, args []string) error { return cmdChannel(s, args, "gossip") }

// ---------------------------------------------------------------------------
// Emote / Say
// ---------------------------------------------------------------------------

// cmdEmote broadcasts a roleplay action to the room.
// Source: src/act.wizard.c do_echo(), SCMD_EMOTE branch.
func cmdEmote(s *Session, args []string) error {
	if len(args) == 0 {
		s.Send("Yes.. but what?")
		return nil
	}
	// C do_echo's SCMD_EMOTE branch (act.wizard.c:135-141): a muted (PLR_NOSHOUT)
	// or INT-0 actor cannot express themselves. Fires after the empty-argument
	// gate, before any bytes reach the room.
	if s.player.GetFlags()&(1<<game.PlrNoshout) != 0 || s.player.GetInt() == 0 {
		s.Send("You try to express yourself but cannot!")
		return nil
	}
	// C doubles typed $ signs before do_echo sees them (src/comm.c:1968-1977),
	// so only the sprintf'd "$n " prefix substitutes (src/act.wizard.c:149).
	action := sanitizeMessage(strings.ReplaceAll(strings.Join(args, " "), "$", "$$"))

	return printEmote(s, action)
}

// cmdEmoteText preserves the raw argument bytes (do_echo prints it
// verbatim; src/act.wizard.c:130-151).
func cmdEmoteText(s *Session, argument string) error {
	if argument == "" {
		s.Send("Yes.. but what?")
		return nil
	}
	action := sanitizeMessage(strings.ReplaceAll(argument, "$", "$$"))
	return printEmote(s, action)
}

// printEmote sends the do_echo action to the room (and the actor repeat).
func printEmote(s *Session, action string) error {
	if s.player.GetFlags()&(1<<game.PlrNoshout) != 0 || s.player.GetInt() == 0 {
		s.Send("You try to express yourself but cannot!")
		return nil
	}
	// src/act.wizard.c:144-151: room act first (including arena broadcast),
	// then the actor's repeat preference. Shared Act renders for each recipient.
	format := "$n " + action
	game.Act(s.manager.world, false, s.player, nil, nil, nil, format, "", game.ToRoom)
	if s.player.GetFlags()&(1<<uint(game.PrfNoRepeat)) != 0 {
		s.Send("Okay.\r\n")
	} else {
		game.Act(s.manager.world, false, s.player, nil, nil, nil, format, "", game.ToChar)
	}
	return nil
}

// cmdSay sends a message to the room with punctuation-based variants.
// Source: act.comm.c do_say() lines 824-870
func cmdSay(s *Session, args []string) error {
	text := escapeTypedDollars(sanitizeMessage(strings.Join(args, " ")))
	s.manager.world.DoSay(s.player, text)
	return nil
}

// cmdSayText preserves the raw argument bytes (do_say prints it verbatim;
// src/act.comm.c:759).
func cmdSayText(s *Session, argument string) error {
	text := escapeTypedDollars(sanitizeMessage(argument))
	s.manager.world.DoSay(s.player, text)
	return nil
}

// ---------------------------------------------------------------------------
// Think
// ---------------------------------------------------------------------------

// cmdThink shows a flavor "thinking" message, optionally with a private
// thought broadcast to the room as "$n thinks . o O ( msg )".
// Source: act.comm.c ACMD(do_think) lines 1356-1386
func cmdThink(s *Session, args []string) error {
	if len(args) == 0 {
		return cmdThinkEmpty(s)
	}

	if s.player.GetFlags()&(1<<game.PlrNoshout) != 0 || s.player.GetInt() == 0 {
		s.Send("You try to think aloud, but cannot!")
		return nil
	}

	// src/act.comm.c:1375-1376: the thought text sits inside act's format
	// string, but C's input layer doubles typed $ signs first
	// (src/comm.c:1968-1977), so only the sprintf'd "$n thinks..." prefix
	// substitutes; Go mirrors the doubling on the message.
	return cmdThinkMessage(s, strings.Join(args, " "))
}

// cmdThinkEmpty runs do_think's empty-argument arm (src/act.comm.c:1362-1365).
func cmdThinkEmpty(s *Session) error {
	// act(buf, FALSE, ch, 0, 0, TO_ROOM) — sleepers get nothing and act's
	// $-codes substitute.
	game.Act(s.manager.world, false, s.player, nil, nil, nil,
		"$n thinks about life, the universe, and everything.", "", game.ToRoom)
	s.Send("You think about life, the universe, and everything.")
	return nil
}

// cmdThinkMessage prints the thought text (do_think verbatim; the caller
// owns the empty and mute gates).
func cmdThinkMessage(s *Session, message string) error {
	message = strings.ReplaceAll(message, "$", "$$")
	game.Act(s.manager.world, false, s.player, nil, nil, nil,
		"$n thinks . o O ( "+message+" )", "", game.ToRoom)

	if s.player.Flags&(1<<game.PrfNoRepeat) == 0 {
		s.Send(fmt.Sprintf("You think . o O ( %s )", message))
	} else {
		s.Send("Ok.\n\r")
	}
	return nil
}

// cmdThinkText preserves the raw argument bytes (do_think prints the
// thought verbatim; src/act.comm.c:1356-1386).
func cmdThinkText(s *Session, argument string) error {
	if argument == "" {
		return cmdThinkEmpty(s)
	}
	if s.player.GetFlags()&(1<<game.PlrNoshout) != 0 || s.player.GetInt() == 0 {
		s.Send("You try to think aloud, but cannot!")
		return nil
	}
	return cmdThinkMessage(s, argument)
}

// ---------------------------------------------------------------------------
// Write
// ---------------------------------------------------------------------------

// cmdWrite writes a message on a writable item (paper/scroll).
// Source: act.comm.c do_write() lines 978-1054
// Simplified: requires "pen" and "paper" in inventory.
func cmdWrite(s *Session, args []string) error {
	// Faithful port of do_write (src/act.comm.c:1024-1094); the game layer owns
	// C's two_arguments parsing and every refusal byte (DP-1516 item 7).
	s.manager.world.DoWrite(s.player, strings.Join(args, " "))
	return nil
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

// cmdPage sends an urgent message to one or more remote players.
// Source: act.comm.c do_page() lines 1056-1084
func cmdPage(s *Session, args []string) error {
	return cmdPageText(s, strings.Join(args, " "))
}

// cmdPageText keeps the raw remainder passed by C's half_chop. Unlike the
// usual tokenized command arguments, this preserves internal and trailing
// whitespace in the page body (act.comm.c:1112-1114).
func cmdPageText(s *Session, argument string) error {
	targetName, message := splitPageArguments(argument)
	if targetName == "" {
		s.Send("Whom do you wish to page?")
		return nil
	}

	// Page message with bell chars for urgency — act.comm.c line 1068
	// \007 is the bell character
	pageText := fmt.Sprintf("\x07\x07*%s* %s", s.player.Name, message)
	// C stores its CRLF in buf and act() appends another CRLF. Keep both
	// endings; the extra blank line is observable when two act() calls target
	// the same descriptor (notably page self).
	cActText := pageText + "\r\n\r\n"

	if strings.EqualFold(targetName, "all") {
		if s.player.GetLevel() <= LVL_GOD {
			s.Send("You will never be godly enough to do that!")
			return nil
		}
		for _, target := range s.manager.playingSessionsInDescriptorOrder() {
			if target.player != nil && target.player.GetPosition() > combat.PosSleeping {
				target.Send(cActText)
			}
		}
		return nil
	}

	target := s
	if !strings.EqualFold(targetName, "self") && !strings.EqualFold(targetName, "me") {
		// C do_page resolves with get_char_vis (src/act.comm.c:1082-1083) and
		// then requires a live descriptor: room first, then the players-only
		// world pass, both CAN_SEE-gated. The session fallback is fixture-only
		// and stays visibility-gated so an invisible target still gets C's
		// refusal.
		target = nil
		if resolved, ok := s.manager.world.ResolveCharWorld(s.player, targetName); ok && resolved.Player != nil {
			target = findSessionForPlayer(s.manager, resolved.Player)
		}
		if target == nil {
			if sess := findSessionByName(s.manager, targetName); sess != nil && sess.player != nil && game.CanSee(s.player, sess.player) {
				target = sess
			}
		}
	}
	if target == nil || target.player == nil || !target.authenticated {
		s.Send("There is no such person in the game!")
		return nil
	}
	if target.player.GetPosition() > combat.PosSleeping {
		target.Send(cActText)
	}
	if s.player.GetFlags()&(1<<uint(game.PrfNoRepeat)) != 0 {
		s.Send("Okay.")
	} else {
		s.Send(cActText)
	}

	return nil
}

// splitPageArguments mirrors C any_one_arg + skip_spaces: the target is the
// first case-folded token, while the message keeps all remaining spacing.
func splitPageArguments(argument string) (target, message string) {
	argument = strings.TrimLeft(argument, cCommandWhitespace)
	if argument == "" {
		return "", ""
	}
	if idx := strings.IndexAny(argument, cCommandWhitespace); idx >= 0 {
		return strings.ToLower(argument[:idx]), strings.TrimLeft(argument[idx+1:], cCommandWhitespace)
	}
	return strings.ToLower(argument), ""
}

// ---------------------------------------------------------------------------
// Auction / Gratz / Newbie Channel / Clan Tell
// ---------------------------------------------------------------------------

// cmdAuction sends a message on the auction channel.
// Source: act.comm.c do_gen_comm() SCMD_AUCTION
func cmdAuction(s *Session, args []string) error { return cmdChannel(s, args, "auction") }

// cmdCTell sends a message on the clan tell channel.
// Source: act.comm.c do_ctell()
func cmdCTell(s *Session, args []string) error {
	message := sanitizeMessage(strings.Join(args, " "))
	// C do_ctell handles the immortal clan-number syntax and all sender/channel
	// gates inside the command path (act.comm.c:1451-1565). Keep those gates in
	// the game layer so direct ExecCTell callers and player dispatch agree.
	s.manager.world.ExecCTell(s.player, message)
	return nil
}

// cmdCTellText preserves the raw argument remainder (do_ctell prints it
// verbatim after skip_spaces; act.comm.c:1451-1565).
func cmdCTellText(s *Session, argument string) error {
	s.manager.world.ExecCTell(s.player, sanitizeMessage(argument))
	return nil
}

// ---------------------------------------------------------------------------
// AFK
// ---------------------------------------------------------------------------
