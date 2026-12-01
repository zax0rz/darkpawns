package telemetry

import (
	"testing"
	"time"
)

func TestSnapshotReleaseTimestampIsIsolated(t *testing.T) {
	h := New(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h.ObserveRelease(Release{Identity: "first"}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	h.ObserveRelease(Release{Identity: "second"}, time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	snapshot := h.Snapshot()
	original := *snapshot.Release.UpdatedAt
	*snapshot.Release.UpdatedAt = time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := *h.Snapshot().Release.UpdatedAt; !got.Equal(original) {
		t.Fatalf("snapshot mutation changed stored timestamp to %s, want %s", got, original)
	}
}
