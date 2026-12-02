package game

import (
	"testing"

	"github.com/zax0rz/darkpawns/pkg/parser"
)

func newLoadedBagForWeightTest(bareWeight, contentWeight, capacity int) *ObjectInstance {
	bag := NewObjectInstance(&parser.Obj{
		VNum:      9801,
		Keywords:  "bag",
		ShortDesc: "a leather bag",
		LongDesc:  "A leather bag lies here.",
		TypeFlag:  15, // ITEM_CONTAINER
		WearFlags: [4]int{1, 0, 0, 0},
		Values:    [4]int{capacity, 0, 0, 0},
		Weight:    bareWeight,
	}, -1)
	if contentWeight > 0 {
		stone := NewObjectInstance(&parser.Obj{
			VNum:      9802,
			Keywords:  "stone",
			ShortDesc: "a heavy stone",
			LongDesc:  "A heavy stone lies here.",
			WearFlags: [4]int{1, 0, 0, 0},
			Weight:    contentWeight,
		}, -1)
		bag.AddToContainer(stone)
	}
	return bag
}

// TestMobContainerWeightChecksUseTotalWeight verifies that all four mobile
// object-weight checks use GetTotalWeight() (matching C's GET_OBJ_WEIGHT
// including contents, src/handler.c:952-956,975-985):
//   - npcPerformPut (src/act.item.c:55)
//   - mobileCanCarryStolen (src/act.other.c:427-428,468-469)
//   - canGetObject *MobInstance arm (src/utils.h:543-549)
func TestMobContainerWeightChecksUseTotalWeight(t *testing.T) {
	w, _ := newMobactTestWorld(t)

	mob := newMobactTestMob(w, 9800, 10, 0, "sentinel")
	mob.Str = 11
	mob.Dex = 11
	mob.CopyBaseAttributes()

	// 1. npcPerformPut: outer pack (weight=5, cap=20), inner bag (bare=2, content=28 -> total=30).
	// Bare sum 5+2=7 <= 20, total sum 5+30=35 > 20 -> must refuse.
	outer := newLoadedBagForWeightTest(5, 0, 20)
	inner := newLoadedBagForWeightTest(2, 28, 30)
	mob.Inventory = append(mob.Inventory, outer, inner)
	w.npcPerformPut(mob, inner, outer)
	if len(outer.Contains) != 0 {
		t.Fatalf("npcPerformPut placed loaded inner bag (total=30) into cap-20 outer container")
	}

	// 2. mobileCanCarryStolen & canGetObject: STR 11 -> max carry weight 115.
	// Give mob 100 lbs; target bag has bare=2, content=28 -> total=30.
	// Bare sum 100+2=102 < 115, total sum 100+30=130 > 115 -> both must refuse.
	mob.Inventory = []*ObjectInstance{newLoadedBagForWeightTest(100, 0, 100)}
	heavyBag := newLoadedBagForWeightTest(2, 28, 30)
	w.AddItemToRoom(heavyBag, 1001)

	if mobileCanCarryStolen(mob, heavyBag) {
		t.Fatalf("mobileCanCarryStolen allowed loaded bag (total=30) over carry limit 115 (carrying=100)")
	}
	if w.canGetObject(mob, heavyBag) {
		t.Fatalf("canGetObject allowed loaded bag (total=30) over carry limit 115 (carrying=100)")
	}
}
