package history

import (
	"testing"
	"time"
)

// Lag is a quarter hour plus MaxGap plus one tick of Run.
func TestRecorderLag(t *testing.T) {
	r := NewRecorder(nil, nil, Config{})
	if got := r.Lag(); got != 21*time.Minute {
		t.Fatalf("lag %v, want 21m", got)
	}
	r = NewRecorder(nil, nil, Config{MaxGap: 10 * time.Minute})
	if got := r.Lag(); got != 26*time.Minute {
		t.Fatalf("lag %v, want 26m", got)
	}
}
