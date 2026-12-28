package session

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/zax0rz/darkpawns/pkg/combat"
	"github.com/zax0rz/darkpawns/pkg/command"
	"github.com/zax0rz/darkpawns/pkg/game"
)

func cmdLook(s *Session, args []string) error {
	return cmdLookForBody(s, s.player, args)
}

func cmdLookBody(ctx command.ExecutionContext, args []string) error {
	return cmdLookForBody(commandSessionFromContext(ctx), ctx.Body, args)
}

func cmdLookForBody(s *Session, body combat.Combatant, args []string) error {
	if s == nil || body == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservation(s.manager.world.DoLook(body, "look", strings.Join(args, " ")), "")
}

// cmdMovementLook is the one allowed observation/movement cross-cut: C room
// entry honors BRIEF, while an explicit look always ignores it.
func cmdMovementLook(s *Session) error {
	s.manager.mu.RLock()
	player := s.player
	s.manager.mu.RUnlock()
	if player == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservationForPlayer(s.manager.world.DoLookRoom(player, false), "", player)
}

func cmdReadBody(ctx command.ExecutionContext, args []string) error {
	return cmdReadForBody(commandSessionFromContext(ctx), ctx.Body, args)
}

func cmdReadForBody(s *Session, body combat.Combatant, args []string) error {
	if s == nil || body == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservation(s.manager.world.DoLook(body, "read", strings.Join(args, " ")), "")
}

func cmdExamineBody(ctx command.ExecutionContext, args []string) error {
	return cmdExamineForBody(commandSessionFromContext(ctx), ctx.Body, args)
}

func cmdExamineForBody(s *Session, body combat.Combatant, args []string) error {
	if s == nil || body == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservation(s.manager.world.DoExamine(body, strings.Join(args, " ")), "")
}

func cmdExitsBody(ctx command.ExecutionContext, _ []string) error {
	return cmdExitsForBody(commandSessionFromContext(ctx), ctx.Body)
}

func cmdExitsForBody(s *Session, body combat.Combatant) error {
	if s == nil || body == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservation(s.manager.world.DoExits(body), "")
}

func cmdDiagnoseBody(ctx command.ExecutionContext, args []string) error {
	return cmdDiagnoseForBody(commandSessionFromContext(ctx), ctx.Body, args)
}

func cmdDiagnoseForBody(s *Session, body combat.Combatant, args []string) error {
	if s == nil || body == nil {
		return fmt.Errorf("not logged in")
	}
	return s.sendObservation(s.manager.world.DoDiagnose(body, strings.Join(args, " ")), "")
}

// sendObservation is the thin dual renderer: game-owned messages travel
// through act(), while RoomView is translated to the unchanged WebSocket
// StateData/RoomState schema. Non-room observations only emit text.
func (s *Session) sendObservation(result game.ObservationResult, token string) error {
	return s.sendObservationForPlayer(result, token, s.player)
}

func (s *Session) sendObservationForPlayer(result game.ObservationResult, token string, player *game.Player) error {
	s.manager.world.RenderObservationMessages(result)
	if result.Room == nil {
		return nil
	}
	// Structural MUDcast capture: restate the typed room view for the
	// stream. Player-facing bytes above are unchanged; captureMUDcastRoomView
	// itself enforces the live/playing/non-switched/mask gates.
	s.captureMUDcastRoomView(player, result.Room)

	state := StateData{
		Player: observationPlayerState(player),
		Room:   observationRoomState(result.Room),
		Token:  token,
	}
	message, err := json.Marshal(ServerMessage{Type: MsgState, Data: state})
	if err != nil {
		return fmt.Errorf("marshal observation state: %w", err)
	}
	s.sendGuarded(message)
	return nil
}

func observationPlayerState(player *game.Player) PlayerState {
	if player == nil {
		return PlayerState{}
	}
	v := player.VitalsSnapshot()
	return PlayerState{
		Name:      player.Name,
		Health:    v.Health,
		MaxHealth: v.MaxHealth,
		Mana:      v.Mana,
		MaxMana:   v.MaxMana,
		Move:      v.Move,
		MaxMove:   v.MaxMove,
		Gold:      v.Gold,
		Level:     v.Level,
		Class:     game.ClassNames[v.Class],
		Race:      game.RaceNames[player.Race],
		Str:       player.GetStr(),
		Int:       player.GetInt(),
		Wis:       player.GetWis(),
		Dex:       player.GetDex(),
		Con:       player.GetCon(),
		Cha:       player.GetCha(),
	}
}

func observationRoomState(view *game.RoomView) RoomState {
	if view == nil {
		return RoomState{}
	}
	doors := make([]DoorInfo, 0, len(view.Doors))
	for _, door := range view.Doors {
		doors = append(doors, DoorInfo{
			Direction: door.Direction,
			Closed:    door.Closed,
			Locked:    door.Locked,
		})
	}
	return RoomState{
		VNum:        view.VNum,
		Name:        view.Name,
		Description: view.Description,
		Exits:       append([]string(nil), view.Exits...),
		Doors:       doors,
		Players:     append([]string(nil), view.Players...),
		Mobs:        append([]string(nil), view.Mobs...),
		Items:       append([]string(nil), view.Items...),
	}
}

func (s *Session) sendRoomObservation(roomVNum int, ignoreBrief bool, token string) {
	result := s.manager.world.DoLookRoomAt(s.player, roomVNum, ignoreBrief)
	if err := s.sendObservation(result, token); err != nil {
		slog.Error("send room observation", "player", s.playerName, "room", roomVNum, "error", err)
	}
}
