package olc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestUpdateNewZoneIndexConcurrentPreservesEntries(t *testing.T) {
	worldPath := t.TempDir()
	zoneDir := filepath.Join(worldPath, "wld")
	if err := os.MkdirAll(zoneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	indexPath := filepath.Join(zoneDir, "index")
	if err := os.WriteFile(indexPath, []byte("1.wld\n$\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	const updates = 64
	start := make(chan struct{})
	errs := make(chan error, updates)
	var wg sync.WaitGroup
	for i := range updates {
		wg.Add(1)
		go func(number int) {
			defer wg.Done()
			<-start
			errs <- UpdateNewZoneIndex(worldPath, number, "wld")
		}(100 + i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("concurrent index update: %v", err)
		}
	}

	data, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	entries := make(map[string]int)
	for entry := range strings.FieldsSeq(string(data)) {
		entries[entry]++
	}
	if entries["1.wld"] != 1 {
		t.Errorf("original live entry count = %d, want 1", entries["1.wld"])
	}
	for number := 100; number < 100+updates; number++ {
		entry := fmt.Sprintf("%d.wld", number)
		if entries[entry] != 1 {
			t.Errorf("live index entry %s count = %d, want 1", entry, entries[entry])
		}
	}
}
