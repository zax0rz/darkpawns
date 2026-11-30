package game

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/pkg/common"
)

func HouseCanEnter(ch *Player, houseVNum int, control []HouseControl) bool {
	// GRGOD+ always allowed
	if ch.GetLevel() >= LVL_GRGOD {
		return true
	}

	i := findHouse(control, houseVNum)
	if i < 0 {
		return true // house doesn't exist — allow
	}

	h := control[i]
	switch h.Mode {
	case HousePriv:
		if int64(ch.GetID()) == h.Owner {
			return true
		}
		for j := 0; j < h.NumOfGuests; j++ {
			if int64(ch.GetID()) == h.Guests[j] {
				return true
			}
		}
		return false
	}

	return true
}

// ---------------------------------------------------------------------------
// House_save_all — crash-save all houses flagged for save
// ---------------------------------------------------------------------------

// HouseSaveAll crash-saves all houses that have the crash flag set.
// In C: House_save_all() — iterates houses, checks ROOM_HOUSE_CRASH flag.
func (w *World) HcontrolListHouses(ch *Player) {
	w.mu.RLock()
	control := w.HouseControl
	w.mu.RUnlock()

	if len(control) == 0 {
		ch.SendMessage("No houses have been defined.\r\n")
		return
	}

	var b strings.Builder
	b.WriteString("Address  Atrium  Build Date  Guests  Owner        Last Paymt Key\r\n")
	b.WriteString("-------  ------  ----------  ------  ------------ ---------- ---\r\n")

	for i := range control {
		h := &control[i]
		// Skip houses whose owner no longer exists
		ownerName := ""
		if getPlayerNameByID != nil {
			var err error
			ownerName, err = getPlayerNameByID(h.Owner)
			if err != nil {
				slog.Error("could not look up house owner", "owner_id", h.Owner, "error", err)
				continue
			}
		}
		if ownerName == "" {
			continue
		}

		builtOn := "Unknown"
		if h.BuiltOn != 0 {
			builtOn = time.Unix(h.BuiltOn, 0).Local().Format("Mon Jan _2")
		}

		lastPay := "None"
		if h.LastPayment != 0 {
			lastPay = time.Unix(h.LastPayment, 0).Local().Format("Mon Jan _2")
		}

		fmt.Fprintf(&b, "%7d %7d  %-10s    %2d    %-12s %-10s %d\r\n",
			h.VNum, h.Atrium, builtOn, h.NumOfGuests,
			toTitle(toLower(ownerName)), lastPay, h.Key)

		if h.NumOfGuests > 0 {
			b.WriteString("     Guests: ")
			for j := 0; j < h.NumOfGuests; j++ {
				gName := ""
				if getPlayerNameByID != nil {
					var err error
					gName, err = getPlayerNameByID(h.Guests[j])
					if err != nil {
						slog.Error("could not look up house guest", "guest_id", h.Guests[j], "error", err)
					}
				}
				if gName == "" {
					gName = "<UNDEF>"
				}
				b.WriteString(toTitle(toLower(gName)))
				b.WriteString(" ")
			}
			b.WriteString("\r\n")
		}
	}

	ch.SendMessage(b.String())
}

// HcontrolBuildHouse creates a new house.
// In C: hcontrol_build_house()
func (w *World) HcontrolBuildHouse(ch *Player, arg string) {
	args := strings.Fields(arg)
	if len(args) < 3 {
		ch.SendMessage(HcontrolFormat)
		return
	}

	// C's atoi() returns zero for a non-numeric token. Keep that behavior at
	// this command boundary; inventing an "invalid vnum" branch changes the
	// player-facing path (house.c:398-404).
	virtHouse := common.AtoiC(args[0])
	message := ""
	var save bool

	w.mu.Lock()
	if len(w.HouseControl) >= MaxHouses {
		message = "Max houses already defined.\r\n"
	} else {
		// First arg: house vnum
		realHouse := w.rooms[virtHouse]
		if realHouse == nil {
			message = "No such room exists.\r\n"
		} else if findHouse(w.HouseControl, virtHouse) >= 0 {
			message = "House already exists.\r\n"
		} else {
			// Second arg: exit direction
			dirName := strings.ToLower(args[1])
			exitNum := houseExitDirectionIndex(dirName)
			if exitNum < 0 {
				message = fmt.Sprintf("'%s' is not a valid direction.\r\n", dirName)
			} else {
				destVNum := toRoom(realHouse, exitNum)
				if destVNum < 0 {
					message = fmt.Sprintf("There is no exit %s from room %d.\r\n", dirName, virtHouse)
				} else {
					destRoom := w.rooms[destVNum]
					if destRoom == nil {
						message = "Destination room does not exist.\r\n"
					} else if toRoom(destRoom, revDir[exitNum]) != virtHouse {
						message = "A house's exit must be a two-way door.\r\n"
					} else {
						// The live lookup reads World.players and therefore takes the
						// same world read lock used by Player.SendMessage. Release
						// the writer lock around it; otherwise a valid build can
						// deadlock before it reaches the player-facing response.
						// Always registered by session.NewManager / cmd/server.
						owner := int64(-1)
						if lookup := getPlayerIDByName; lookup != nil {
							w.mu.Unlock()
							var err error
							owner, err = lookup(args[2])
							if err != nil {
								slog.Error("could not look up house owner name", "name", args[2], "error", err)
							}
							w.mu.Lock()
						}
						if owner < 0 {
							message = fmt.Sprintf("Unknown player '%s'.\r\n", toLower(args[2]))
						} else {
							now := time.Now().Unix()
							w.HouseControl = append(w.HouseControl, HouseControl{
								VNum:    virtHouse,
								Atrium:  destVNum,
								ExitNum: exitNum,
								BuiltOn: now,
								Owner:   owner,
								Key:     -1, // NOTHING
							})

							setRoomFlag(realHouse, RoomFlagHouse)
							setRoomFlag(realHouse, RoomFlagPriv)
							setRoomFlag(destRoom, RoomFlagAtrium)
							message = "House built.  Mazel tov!\r\n"
							save = true
						}
					}
				}
			}
		}
	}
	w.mu.Unlock()

	if message != "" {
		ch.SendMessage(message)
	}
	if save {
		w.saveHouseControl()
	}
}

// houseExitDirectionIndex returns the first direction matching the given name.
func houseExitDirectionIndex(dirName string) int {
	for i, direction := range dirs {
		if direction == dirName || strings.HasPrefix(direction, dirName) {
			return i
		}
	}
	return -1
}

// HcontrolDestroyHouse deletes a house.
// In C: hcontrol_destroy_house()
func (w *World) HcontrolDestroyHouse(ch *Player, arg string) {
	args := strings.Fields(arg)
	if len(args) < 1 || args[0] == "" {
		ch.SendMessage(HcontrolFormat)
		return
	}

	vnum := common.AtoiC(args[0])

	w.mu.Lock()
	i := findHouse(w.HouseControl, vnum)
	if i < 0 {
		w.mu.Unlock()
		ch.SendMessage("Unknown house.\r\n")
		return
	}

	h := w.HouseControl[i]

	// Clear atrium flag
	realAtrium := w.rooms[h.Atrium]
	if realAtrium != nil {
		removeRoomFlag(realAtrium, RoomFlagAtrium)
	}

	// Clear house flags
	realHouse := w.rooms[h.VNum]
	if realHouse != nil {
		removeRoomFlag(realHouse, RoomFlagHouse)
		removeRoomFlag(realHouse, RoomFlagCrash)
	}

	// Delete house file
	houseDeleteFile(h.VNum)

	// Remove from slice
	w.HouseControl = append(w.HouseControl[:i], w.HouseControl[i+1:]...)

	// Re-set atrium flags on remaining houses that may share this atrium
	for j := range w.HouseControl {
		ra := w.rooms[w.HouseControl[j].Atrium]
		if ra != nil {
			setRoomFlag(ra, RoomFlagAtrium)
		}
	}
	w.mu.Unlock()

	ch.SendMessage("House deleted.\r\n")
	w.saveHouseControl()
}

// HcontrolPayHouse records a payment for a house.
// In C: hcontrol_pay_house()
func (w *World) HcontrolPayHouse(ch *Player, arg string) {
	args := strings.Fields(arg)
	if len(args) < 1 || args[0] == "" {
		ch.SendMessage(HcontrolFormat)
		return
	}

	vnum := common.AtoiC(args[0])

	w.mu.Lock()
	i := findHouse(w.HouseControl, vnum)
	if i < 0 {
		w.mu.Unlock()
		ch.SendMessage("Unknown house.\r\n")
		return
	}

	chName := ch.GetName()
	payload := fmt.Sprintf("Payment for house %s collected by %s.", args[0], chName)
	level := max(LVL_IMMORT, ch.GetInvisLevel())
	// Release World.mu before delivering: MudLog fans out through
	// Player.SendMessage, which re-acquires World.mu (read) for the
	// MessageSink. Holding the write lock across the broadcast
	// deadlocks the live server (the milestone-provider unit rig does
	// not, so it stays green while the census sees silence). The
	// observer line still precedes the actor reply and the save below.
	w.mu.Unlock()

	// house.c:569-570: the argument as typed; NRM, MAX(LVL_IMMORT, invis level).
	MudLog(payload, MudlogNormal, level, true)

	w.mu.Lock()
	if j := findHouse(w.HouseControl, vnum); j >= 0 {
		w.HouseControl[j].LastPayment = time.Now().Unix()
	}
	w.mu.Unlock()

	w.saveHouseControl()
	ch.SendMessage("Payment recorded.\r\n")
}

// HcontrolSetKey sets the key vnum for a house.
// In C: hcontrol_set_key()
func (w *World) HcontrolSetKey(ch *Player, arg string) {
	args := strings.Fields(arg)
	if len(args) < 2 {
		ch.SendMessage(HcontrolFormat)
		return
	}

	vnum := common.AtoiC(args[0])
	keyVNum := common.AtoiC(args[1])

	w.mu.Lock()
	i := findHouse(w.HouseControl, vnum)
	if i < 0 {
		w.mu.Unlock()
		ch.SendMessage("That house doesn't exist!\r\n")
		return
	}

	// Validate key object exists
	if _, ok := w.objs[keyVNum]; !ok {
		w.mu.Unlock()
		ch.SendMessage("That object doesn't exist!\r\n")
		return
	}

	w.HouseControl[i].Key = keyVNum
	w.mu.Unlock()

	w.saveHouseControl()
	ch.SendMessage("House key set.\r\n")
}

// Hcontrol is the dispatcher for the hcontrol command.
// In C: ACMD(do_hcontrol)
func (w *World) Hcontrol(ch *Player, argument string) {
	args := strings.Fields(argument)
	if len(args) < 1 {
		ch.SendMessage(HcontrolFormat)
		return
	}

	subCmd := strings.ToLower(args[0])
	rest := ""
	if len(args) > 1 {
		rest = strings.Join(args[1:], " ")
	}

	switch {
	case isAbbrev(subCmd, "build"):
		w.HcontrolBuildHouse(ch, rest)
	case isAbbrev(subCmd, "destroy"):
		w.HcontrolDestroyHouse(ch, rest)
	case isAbbrev(subCmd, "pay"):
		w.HcontrolPayHouse(ch, rest)
	case isAbbrev(subCmd, "show"):
		w.HcontrolListHouses(ch)
	case isAbbrev(subCmd, "key"):
		w.HcontrolSetKey(ch, rest)
	default:
		ch.SendMessage(HcontrolFormat)
	}
}

// ---------------------------------------------------------------------------
// do_house — player-facing house command for guest management
// ---------------------------------------------------------------------------

// DoHouse handles the "house" command for guest management and ownership transfer.
// In C: ACMD(do_house)
