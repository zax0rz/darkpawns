package session

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// ---------------------------------------------------------------------------
// Social commands (ported from act.other.c / act.social.c)
// ---------------------------------------------------------------------------

// cmdInsult hurls a randomized insult at a target in the room.
// Source: src/act.social.c do_insult() — game.DoInsult implements the logic.
func cmdInsult(s *Session, args []string) error {
	if s.player == nil {
		return nil
	}
	s.manager.world.ExecInsult(s.player, strings.Join(args, " "))
	return nil
}

// cmdDream prints the daydream/sleep-dream flavor message.
// Source: src/act.social.c do_dream() — game.DoDream implements the logic.
func cmdDream(s *Session, args []string) error {
	if s.player == nil {
		return nil
	}
	s.manager.world.ExecDream(s.player)
	return nil
}

// cmdAlias manages a player's command aliases.
func cmdAlias(s *Session, args []string) error {
	if s.player == nil {
		return nil
	}

	if len(args) == 0 {
		return cmdAliasList(s)
	}
	if len(args) == 1 {
		return cmdAliasDelete(s, args[0])
	}
	if len(args) >= 2 {
		replacement := " " + strings.Join(args[1:], " ") // C's repl points after the alias token
		return cmdAliasSet(s, args[0], replacement)
	}
	return nil
}

// cmdAliasText preserves the raw argument remainder (do_alias's repl is
// stored verbatim; src/interpreter.c:981-1030).
func cmdAliasText(s *Session, raw string) error {
	name, repl := aliasNameAndRepl(raw)
	if name == "" {
		return cmdAliasList(s)
	}
	if repl == "" {
		return cmdAliasDelete(s, name)
	}
	return cmdAliasSet(s, name, " "+repl)
}

// aliasNameAndRepl mirrors C's any_one_arg: the first token, then the
// leading-trimmed remainder, both case-preserved.
func aliasNameAndRepl(raw string) (string, string) {
	raw = strings.TrimLeft(raw, " \t\r\n\v\f")
	if raw == "" {
		return "", ""
	}
	if idx := strings.IndexAny(raw, " \t\r\n\v\f"); idx >= 0 {
		return raw[:idx], strings.TrimLeft(raw[idx+1:], " \t\r\n\v\f")
	}
	return raw, ""
}

func cmdAliasList(s *Session) error {
	if s.player == nil {
		return nil
	}
	player := s.player
	{
		aliases := player.Aliases
		s.Send("Currently defined aliases:\r\n")
		if len(aliases) == 0 {
			s.Send(" None.\r\n")
			return nil
		}
		for _, a := range aliases {
			s.Send(fmt.Sprintf("%-15s %s\r\n", a.Alias, a.Replacement))
		}
		return nil
	}
}

func cmdAliasDelete(s *Session, aliasName string) error {
	if s.player == nil {
		return nil
	}
	player := s.player
	{
		aliasName = strings.ToLower(aliasName)
		for i, a := range player.Aliases {
			if strings.EqualFold(a.Alias, aliasName) {
				player.Aliases = append(player.Aliases[:i], player.Aliases[i+1:]...)
				if err := game.WriteAliases(player.Name, player.Aliases); err != nil {
					slog.Error("failed to save aliases on delete", "player", player.Name, "error", err)
				}
				s.Send("Alias deleted.")
				return nil
			}
		}
		s.Send("No such alias.\r\n")
		return nil
	}
}

func cmdAliasSet(s *Session, aliasName string, replacement string) error {
	if s.player == nil {
		return nil
	}
	player := s.player
	{
		aliasName = strings.ToLower(aliasName)
		replacement = collapseDoubledDollar(replacement)
		if len(replacement) > 120 {
			s.Send("Maximum alias length is 120 characters. Yours has been truncated.\r\n")
			replacement = replacement[:120]
		}
		aliasType := game.AliasSimple
		if strings.ContainsAny(replacement, ";$") {
			aliasType = game.AliasComplex
		}

		// C removes an existing definition before handling a redefine or the
		// protected name. New definitions are inserted at the head of the list.
		for i := range player.Aliases {
			if strings.EqualFold(player.Aliases[i].Alias, aliasName) {
				player.Aliases = append(player.Aliases[:i], player.Aliases[i+1:]...)
				break
			}
		}
		if aliasName == "alias" {
			s.Send("You can't alias 'alias'.\r\n")
			return nil
		}

		newAliases := append([]game.PlayerAlias{{
			Alias:       aliasName,
			Replacement: replacement,
			Type:        aliasType,
		}}, player.Aliases...)
		// Approved divergence (2026-10-22): C has no alias limit; new aliases are
		// refused past the count/size caps (game.MaxAliasCount, MaxAliasFileBytes).
		// Redefinitions are count-neutral and never reach this refusal.
		if len(newAliases) > game.MaxAliasCount || game.AliasFileBytes(newAliases) > game.MaxAliasFileBytes {
			s.Send("You have too many aliases. Delete one first.\r\n")
			return nil
		}
		player.Aliases = newAliases
		if err := game.WriteAliases(player.Name, player.Aliases); err != nil {
			slog.Error("failed to save aliases on add", "player", player.Name, "error", err)
		}
		s.Send("Alias added.")
		return nil
	}
}

func collapseDoubledDollar(input string) string {
	var b strings.Builder
	b.Grow(len(input))
	for i := 0; i < len(input); i++ {
		b.WriteByte(input[i])
		if input[i] == '$' && i+1 < len(input) && input[i+1] == '$' {
			i++
		}
	}
	return b.String()
}
