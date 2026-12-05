// Command dp-world-vnums prints, as JSON, the room, mob, object, shop and
// zone vnums the server loads from a world directory, read through the same
// pkg/parser path the server boots with (each kind's index file).
//
// The website's parsers must describe exactly this world;
// website/scripts/test_world_index.py compares their output against it.
// It only reads: nothing here changes how the server loads the world.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"slices"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

type dump struct {
	Rooms     []int          `json:"rooms"`
	Mobs      []int          `json:"mobs"`
	Objects   []int          `json:"objects"`
	Shops     []int          `json:"shops"`
	Zones     []int          `json:"zones"`
	RoomNames map[int]string `json:"room_names"`
}

func uniqueSorted(vnums []int) []int {
	slices.Sort(vnums)
	return slices.Compact(vnums)
}

func main() {
	worldDir := flag.String("world", "lib/world", "world directory (the server's -world)")
	flag.Parse()

	w, err := parser.ParseWorld(*worldDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dp-world-vnums:", err)
		os.Exit(1)
	}

	d := dump{RoomNames: make(map[int]string, len(w.Rooms))}
	for i := range w.Rooms {
		r := &w.Rooms[i]
		d.Rooms = append(d.Rooms, r.VNum)
		// Later definitions replace earlier ones, as pkg/game indexes them.
		d.RoomNames[r.VNum] = r.Name
	}
	for i := range w.Mobs {
		d.Mobs = append(d.Mobs, w.Mobs[i].VNum)
	}
	for i := range w.Objs {
		d.Objects = append(d.Objects, w.Objs[i].VNum)
	}
	for i := range w.Shops {
		d.Shops = append(d.Shops, w.Shops[i].VNum)
	}
	for _, z := range w.Zones {
		d.Zones = append(d.Zones, z.Number)
	}
	d.Rooms = uniqueSorted(d.Rooms)
	d.Mobs = uniqueSorted(d.Mobs)
	d.Objects = uniqueSorted(d.Objects)
	d.Shops = uniqueSorted(d.Shops)
	d.Zones = uniqueSorted(d.Zones)

	enc := json.NewEncoder(os.Stdout)
	if err := enc.Encode(d); err != nil {
		fmt.Fprintln(os.Stderr, "dp-world-vnums:", err)
		os.Exit(1)
	}
}
