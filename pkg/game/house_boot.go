package game

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
)

func (w *World) HouseBoot() {
	w.mu.Lock()
	w.HouseControl = nil
	w.mu.Unlock()

	data, err := os.ReadFile(houseControlFilename)
	if err != nil {
		if os.IsNotExist(err) {
			BasicMudLog("House control file does not exist.")
		} else {
			BasicMudLog(fmt.Sprintf("Error reading house control file: %v", err))
		}
		w.HouseControl = make([]HouseControl, 0)
		return
	}

	var houseControl []HouseControl
	if err := json.Unmarshal(data, &houseControl); err != nil {
		BasicMudLog(fmt.Sprintf("Error parsing house control file: %v", err))
		w.HouseControl = make([]HouseControl, 0)
		return
	}

	// Validate and filter records
	var valid []HouseControl
	for i := range houseControl {
		h := &houseControl[i]
		// An absent owner invalidates the record, but a lookup error is
		// transient and must not erase the house from the control file.
		if getPlayerNameByID != nil {
			ownerName, lookupErr := getPlayerNameByID(h.Owner)
			if lookupErr != nil {
				slog.Error("could not verify house owner during boot", "owner_id", h.Owner, "error", lookupErr)
			} else if ownerName == "" {
				continue
			}
		}

		// House room must exist
		realHouse := w.rooms[h.VNum]
		if realHouse == nil {
			continue
		}

		// Not already a house
		if findHouse(valid, h.VNum) >= 0 {
			continue
		}

		// Atrium must exist
		realAtrium := w.rooms[h.Atrium]
		if realAtrium == nil {
			continue
		}

		// Exit number must be valid
		if h.ExitNum < 0 || h.ExitNum >= len(dirs) {
			continue
		}

		// TOROOM must match atrium
		if toRoom(realHouse, h.ExitNum) != h.Atrium {
			continue
		}

		valid = append(valid, *h)

		// Set room flags
		setRoomFlag(realHouse, RoomFlagHouse)
		setRoomFlag(realAtrium, RoomFlagAtrium)

		// Load house contents
		w.houseLoad(h.VNum)
	}

	w.HouseControl = valid
	w.saveHouseControl()
}

// ---------------------------------------------------------------------------
// House control file I/O
// ---------------------------------------------------------------------------

// saveHouseControl writes the house control records to JSON.
// In C: House_save_control() — fwrite binary records.
