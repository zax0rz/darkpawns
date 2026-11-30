package db

import (
	"database/sql"
	"errors"
)

// House player-id lookups for the house system's dependency-injected
// get_id_by_name / get_name_by_id pair (game.RegisterHousePlayerLookup).
// C's helpers read the player index file (src/house.c:41-58 via the
// players.ipt index); the port reads the players table with the same
// case-insensitive name matching GetPlayer uses.

// HousePlayerLookups returns the nameByID and idByName pair the game registers
// at startup. A missing row uses C's empty-name/-1 sentinels; all other query
// failures remain errors so house boot cannot mistake a database outage for a
// deleted owner.
func (db *DB) HousePlayerLookups() (nameByID func(int64) (string, error), idByName func(string) (int64, error)) {
	nameByID = func(id int64) (string, error) {
		var name string
		if err := db.queryRow(`SELECT name FROM players WHERE id = ?`, id).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", nil
			}
			return "", err
		}
		return name, nil
	}
	idByName = func(name string) (int64, error) {
		var id int64
		if err := db.queryRow(`SELECT id FROM players WHERE lower(name) = lower(?)`, name).Scan(&id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return -1, nil
			}
			return -1, err
		}
		return id, nil
	}
	return nameByID, idByName
}
