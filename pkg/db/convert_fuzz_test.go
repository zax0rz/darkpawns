package db

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/zax0rz/darkpawns/pkg/game"
)

// FuzzDecodePersistedItems feeds arbitrary saved inventory and equipment
// payloads to the decoder that decides which format a stored column is in. The
// column may hold the current SaveItemData list, a legacy vnum list or slot
// map, or damage; the (#3163) rule is that a non-empty payload which is not one
// of those formats must fail loudly, never quietly restore as an empty item
// list that the next save would write over the real data.
func FuzzDecodePersistedItems(f *testing.F) {
	for _, seed := range []string{
		`[{"vnum":3001,"count":1,"locate":0}]`,
		`[{"vnum":3001,"count":2,"locate":2,"state":{"mail_text":"hello"}}]`,
		`[{"vnum":-1,"count":1,"locate":0,"state":{"mail_text":"* * * * Dark Pawns Mail System * * * *"}}]`,
		`[]`,                        // a genuinely empty inventory
		`[3001,3002]`,               // legacy vnum list
		`{"wielded":3001,"held":1}`, // legacy slot map
		`{"wielded":3001,`,          // truncated
		`{"vnum":3001}`,             // an object, not a list
		`[{"vnum":"notanumber"}]`,   // wrong field type
		`not json`,
		``,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var items []game.SaveItemData
		var vnums []int
		current, err := decodePersistedItems(data, "Fuzzer", "inventory", &items, &vnums)

		var eqItems []game.SaveItemData
		var eqMap map[string]int
		eqCurrent, eqErr := decodePersistedItems(data, "Fuzzer", "equipment", &eqItems, &eqMap)

		if len(data) == 0 {
			// An absent column is not an error: there is nothing stored.
			if current || err != nil || eqCurrent || eqErr != nil {
				t.Fatalf("empty payload = (%v, %v), (%v, %v); want no error and no current format",
					current, err, eqCurrent, eqErr)
			}
			return
		}

		// A payload that decodes must have decoded into something. A nil
		// destination after a non-empty payload means the payload was JSON
		// null (or another shape the format does not have), which is exactly
		// the silent-empty-list restore #3163 is about.
		for _, dec := range []struct {
			field   string
			ok      bool
			err     error
			current any
			legacy  any
		}{
			{"inventory", current, err, items, vnums},
			{"equipment", eqCurrent, eqErr, eqItems, eqMap},
		} {
			if dec.err != nil {
				continue
			}
			decoded := dec.current
			if !dec.ok {
				decoded = dec.legacy
			}
			if isNil(decoded) {
				t.Fatalf("%s: non-empty payload %q decoded as an empty %s value (current=%v)",
					dec.field, data, dec.field, dec.ok)
			}
		}

		// The same bytes must always land in the same format.
		var againItems []game.SaveItemData
		var againVnums []int
		again, againErr := decodePersistedItems(data, "Fuzzer", "inventory", &againItems, &againVnums)
		if again != current || (err == nil) != (againErr == nil) {
			t.Fatalf("decode of %q is not deterministic: (%v, %v) then (%v, %v)",
				data, current, err, again, againErr)
		}

		// The current format round-trips: what was decoded can be encoded and
		// decoded again to the same saved bytes. The comparison is on the
		// encoded form, not the structs, because `omitempty` drops an empty
		// state map and a save/load cycle never sees that difference.
		if err != nil || !current {
			return
		}
		encoded, marshalErr := json.Marshal(items)
		if marshalErr != nil {
			t.Fatalf("re-encoding %d decoded items from %q: %v", len(items), data, marshalErr)
		}
		var roundTrip []game.SaveItemData
		var roundTripVnums []int
		roundCurrent, roundErr := decodePersistedItems(encoded, "Fuzzer", "inventory", &roundTrip, &roundTripVnums)
		if roundErr != nil || !roundCurrent {
			t.Fatalf("re-decoding %q from %q = (%v, %v)", encoded, data, roundCurrent, roundErr)
		}
		reEncoded, reErr := json.Marshal(roundTrip)
		if reErr != nil {
			t.Fatalf("re-encoding the round-tripped items from %q: %v", data, reErr)
		}
		if !bytes.Equal(encoded, reEncoded) {
			t.Fatalf("items from %q did not survive a save/load cycle: %s then %s", data, encoded, reEncoded)
		}
	})
}

// isNil reports whether a decoded destination is nil, treating a nil slice and
// a nil map alike.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}
