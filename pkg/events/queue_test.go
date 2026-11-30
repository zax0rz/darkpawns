package events

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestCreateAndProcess verifies basic event creation and processing.
// Based on event_create() and event_process() in src/events.c.
func TestCreateAndProcess(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		fired.Add(1)
		return 0
	}

	// Schedule event to fire at pulse 5
	eq.Create(5, 100, 200, 300, 42, "test_trigger", 1, fn)

	// Process 4 pulses — event should not fire yet
	for range 4 {
		eq.Process(ctx)
	}
	if fired.Load() != 0 {
		t.Fatalf("event fired too early")
	}

	// Process pulse 5 — event should fire
	eq.Process(ctx)
	if fired.Load() != 1 {
		t.Fatalf("event did not fire, expected 1, got %d", fired.Load())
	}
}

// TestCancel verifies event cancellation.
// Based on event_cancel() in src/events.c lines 69-78.
func TestCancel(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		fired.Add(1)
		return 0
	}

	id := eq.Create(2, 100, 0, 0, 0, "cancel_me", 1, fn)
	eq.Cancel(id)

	// Process past the event time
	for range 5 {
		eq.Process(ctx)
	}

	if fired.Load() != 0 {
		t.Fatalf("cancelled event should not fire")
	}
}

func TestCancelRemovesEventsImmediately(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	fn := func(_ context.Context, _, _, _, _ int, _ string, _ int) int64 { return 0 }

	id := eq.Create(5, 100, 0, 0, 0, "cancel", 1, fn)
	eq.Create(6, 200, 0, 0, 0, "keep", 1, fn)
	eq.Cancel(id)
	if len(eq.events) != 1 || eq.events[0].Source != 200 {
		t.Fatalf("queue after Cancel = %#v, want only source 200", eq.events)
	}

	eq.Create(7, 100, 0, 0, 0, "cancel_by_source", 1, fn)
	if got := eq.CancelBySource(100); got != 1 {
		t.Fatalf("CancelBySource removed %d events, want 1", got)
	}
	if len(eq.events) != 1 || eq.events[0].Source != 200 {
		t.Fatalf("queue after CancelBySource = %#v, want only source 200", eq.events)
	}
}

// TestReenqueue verifies that events with return value > 0 are re-enqueued.
// Source: events.c event_process() lines 93-99 (3/6/98 ejg change).
func TestReenqueue(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		count := fired.Add(1)
		if count < 3 {
			return 2 // re-enqueue after 2 more pulses
		}
		return 0
	}

	eq.Create(1, 100, 0, 0, 0, "reenqueue", 1, fn)

	// Process enough pulses for 3 firings
	for range 10 {
		eq.Process(ctx)
	}

	if fired.Load() != 3 {
		t.Fatalf("expected 3 firings, got %d", fired.Load())
	}
}

// TestPending verifies the Pending() count.
func TestPending(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)

	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 { return 0 }

	if eq.Pending() != 0 {
		t.Fatalf("expected 0 pending, got %d", eq.Pending())
	}

	id1 := eq.Create(10, 100, 0, 0, 0, "a", 1, fn)
	id2 := eq.Create(20, 101, 0, 0, 0, "b", 1, fn)

	if eq.Pending() != 2 {
		t.Fatalf("expected 2 pending, got %d", eq.Pending())
	}

	eq.Cancel(id1)
	if eq.Pending() != 1 {
		t.Fatalf("expected 1 pending after cancel, got %d", eq.Pending())
	}

	eq.Cancel(id2)
	if eq.Pending() != 0 {
		t.Fatalf("expected 0 pending after all cancelled, got %d", eq.Pending())
	}
}

// TestCancelBySource verifies cancelling all events for a given source.
// Used when a mob dies to clean up its pending events.
func TestCancelBySource(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		fired.Add(1)
		return 0
	}

	// Two events for source 100, one for source 200
	eq.Create(2, 100, 0, 0, 0, "a", 1, fn)
	eq.Create(3, 100, 0, 0, 0, "b", 1, fn)
	eq.Create(2, 200, 0, 0, 0, "c", 1, fn)

	cancelled := eq.CancelBySource(100)
	if cancelled != 2 {
		t.Fatalf("expected 2 cancelled, got %d", cancelled)
	}

	// Process past all event times
	for range 5 {
		eq.Process(ctx)
	}

	if fired.Load() != 1 {
		t.Fatalf("expected only source 200's event to fire (1), got %d", fired.Load())
	}
}

// TestDelayMinimum verifies that delay < 1 is clamped to 1.
// Source: events.c event_create() "if (when < 1) when = 1"
func TestDelayMinimum(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		fired.Add(1)
		return 0
	}

	// Pass delay 0 — should be clamped to 1
	eq.Create(0, 100, 0, 0, 0, "now", 1, fn)

	eq.Process(ctx) // pulse 1 — event scheduled for pulse 1, should fire
	if fired.Load() != 1 {
		t.Fatalf("event with delay=0 clamped to 1 should fire on first Process")
	}
}

// TestMultipleEventsSamePulse verifies C's newest-first ordering for equal
// pulse keys (src/queue.c:68-88).
func TestMultipleEventsSamePulse(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var order []string
	var mu sync.Mutex

	fnA := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		mu.Lock()
		order = append(order, "A")
		mu.Unlock()
		return 0
	}
	fnB := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		mu.Lock()
		order = append(order, "B")
		mu.Unlock()
		return 0
	}

	eq.Create(2, 100, 0, 0, 0, "A", 1, fnA)
	eq.Create(2, 101, 0, 0, 0, "B", 1, fnB)

	for range 5 {
		eq.Process(ctx)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "B" || order[1] != "A" {
		t.Fatalf("same-pulse event order = %v, want [B A] (newest first)", order)
	}
}

func TestReenqueueGetsNewestEqualPulseOrder(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()
	var order []string

	var firstFired bool
	first := func(_ context.Context, _, _, _, _ int, _ string, _ int) int64 {
		order = append(order, "A")
		if !firstFired {
			firstFired = true
			return 1
		}
		return 0
	}
	second := func(_ context.Context, _, _, _, _ int, _ string, _ int) int64 {
		order = append(order, "B")
		return 0
	}

	eq.Create(1, 100, 0, 0, 0, "rescheduled", 1, first)
	eq.Create(2, 101, 0, 0, 0, "existing", 1, second)
	eq.Process(ctx)
	eq.Process(ctx)

	if len(order) != 3 || order[0] != "A" || order[1] != "A" || order[2] != "B" {
		t.Fatalf("event order after re-enqueue = %v, want [A A B]", order)
	}
}

// TestFreeAll verifies that FreeAll clears all events.
// Based on event_free_all() in src/events.c lines 114-126.
func TestFreeAll(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 { return 0 }

	eq.Create(10, 100, 0, 0, 0, "a", 1, fn)
	eq.Create(20, 101, 0, 0, 0, "b", 1, fn)

	if eq.Pending() != 2 {
		t.Fatalf("expected 2 pending before FreeAll")
	}

	eq.FreeAll()

	if eq.Pending() != 0 {
		t.Fatalf("expected 0 pending after FreeAll")
	}
}

// TestTimeUntilNext verifies TimeUntilNext returns correct duration.
func TestTimeUntilNext(t *testing.T) {
	eq := NewEventQueue(100 * time.Millisecond)
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 { return 0 }

	// No events
	if eq.TimeUntilNext() != 0 {
		t.Fatalf("expected 0 with no events")
	}

	// Event at pulse 5, current pulse is 0
	eq.Create(5, 100, 0, 0, 0, "future", 1, fn)
	expected := 5 * 100 * time.Millisecond
	if eq.TimeUntilNext() != expected {
		t.Fatalf("expected %v, got %v", expected, eq.TimeUntilNext())
	}
}

// TestTimeUntilNextIgnoresCancelledEvents verifies that cancelled events are
// not treated as the next pending event.
func TestTimeUntilNextIgnoresCancelledEvents(t *testing.T) {
	eq := NewEventQueue(100 * time.Millisecond)
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 { return 0 }

	early := eq.Create(2, 100, 0, 0, 0, "early", 1, fn)
	late := eq.Create(7, 100, 0, 0, 0, "late", 1, fn)

	eq.Cancel(early)
	expected := 7 * 100 * time.Millisecond
	if got := eq.TimeUntilNext(); got != expected {
		t.Fatalf("expected %v after cancelling early event, got %v", expected, got)
	}

	eq.Cancel(late)
	if eq.TimeUntilNext() != 0 {
		t.Fatalf("expected 0 when all events are cancelled, got %v", eq.TimeUntilNext())
	}
}

// TestEventCallbackCanCreateEvents verifies that event callbacks can safely
// call back into the queue without deadlocking.
func TestEventCallbackCanCreateEvents(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	var fired atomic.Int64
	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
		fired.Add(1)
		// Scheduling another event from inside a callback must not deadlock.
		eq.Create(2, 200, 0, 0, 0, "child", 1, func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 {
			fired.Add(1)
			return 0
		})
		return 0
	}

	eq.Create(1, 100, 0, 0, 0, "parent", 1, fn)
	eq.Process(ctx)

	if got := fired.Load(); got != 1 {
		t.Fatalf("expected parent callback to fire once, got %d", got)
	}
	if eq.Pending() != 1 {
		t.Fatalf("expected child event to be pending, got %d", eq.Pending())
	}

	// Process the child event.
	eq.Process(ctx)
	eq.Process(ctx)
	if got := fired.Load(); got != 2 {
		t.Fatalf("expected child callback to fire once, got %d", got)
	}
}

// TestPulseIncrement verifies pulse counter increments each Process call.
func TestPulseIncrement(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := context.Background()

	if eq.Pulse() != 0 {
		t.Fatalf("expected pulse 0 at start")
	}

	for i := 1; i <= 5; i++ {
		eq.Process(ctx)
		if eq.Pulse() != int64(i) {
			t.Fatalf("expected pulse %d, got %d", i, eq.Pulse())
		}
	}
}

// TestCreateRaceWithProcess exercises concurrent Create calls while another
// goroutine drives Process, as session goroutines schedule events while the
// heartbeat processes them.
func TestCreateRaceWithProcess(t *testing.T) {
	eq := NewEventQueue(10 * time.Millisecond)
	ctx := t.Context()

	fn := func(_ context.Context, source, target, obj, arg int, trigger string, et int) int64 { return 0 }

	done := make(chan struct{})
	processed := make(chan struct{})
	go func() {
		defer close(processed)
		for {
			select {
			case <-done:
				return
			default:
				eq.Process(ctx)
			}
		}
	}()

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for range 50 {
				eq.Create(1, i, 0, 0, 0, "race", 1, fn)
			}
		}(i)
	}

	wg.Wait()
	close(done)
	<-processed
}
