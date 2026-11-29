package session

import (
	"fmt"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// ---------------------------------------------------------------------------
// Informative command stubs (act.informative.c)
// These are referenced in commands.go but have partial implementations
// elsewhere that may not compile. Provide minimal stubs for now.
// ---------------------------------------------------------------------------

// cmdTitle sets the player's title, matching C do_title() (src/act.other.c:595-620).
func cmdTitle(s *Session, args []string) error {
	return cmdTitleText(s, strings.Join(args, " "))
}

// cmdTitleText preserves the raw argument bytes (do_title stores and echoes
// the title verbatim; src/act.other.c:595-620).
func cmdTitleText(s *Session, title string) error {
	if s.player == nil {
		return nil
	}

	// C preprocessing: doubled dollars preserved, delete_ansi_controls
	// runs, but no trimming (a trailing space becomes part of the title).
	title = game.DeleteANSIControls(title)

	switch {
	case s.player.IsNPC():
		s.Send("Your title is fine... go away.\r\n")
	case s.player.GetFlags()&(1<<uint(game.PlrNotitle)) != 0:
		s.Send("You can't title yourself -- you shouldn't have abused it!\r\n")
	case strings.Contains(title, "(") || strings.Contains(title, ")"):
		s.Send("Titles can't contain the ( or ) characters.\r\n")
	case len(title) > game.MAX_TITLE_LENGTH:
		s.Send(fmt.Sprintf("Sorry, titles can't be longer than %d characters.\r\n", game.MAX_TITLE_LENGTH))
	default:
		game.SetTitle(s.player, title)
		s.Send(fmt.Sprintf("Okay, you're now %s %s.\r\n", s.player.Name, s.player.Title))
	}
	return nil
}
