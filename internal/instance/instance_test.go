package instance

import (
	"fmt"
	"testing"
	"time"
)

// A second launch must not just vanish: it asks the running copy to show its
// window, then exits.
func TestSecondLaunchSignalsFirst(t *testing.T) {
	name := fmt.Sprintf("SlimChat-test-%d", time.Now().UnixNano())
	first, err := Acquire(name)
	if err != nil || !first.Primary {
		t.Fatalf("first: %+v err=%v", first, err)
	}
	second, err := Acquire(name)
	if err != nil || second.Primary {
		t.Fatalf("second: %+v err=%v", second, err)
	}
	if err := second.SignalShow(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-first.Show:
	case <-time.After(2 * time.Second):
		t.Fatal("running copy was not asked to show")
	}
}
