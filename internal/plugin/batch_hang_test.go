package plugin

import (
	"context"
	"testing"
	"time"
)

// hangProvider is a batch provider whose read never returns and ignores its
// context, like a HomeKit session stuck inside the library. The test releases
// it at the end so the goroutine does not leak.
type hangProvider struct{}

var hangRelease chan struct{}

func (hangProvider) Info() ProviderInfo {
	return ProviderInfo{Type: "test-hang", Name: "Test hang", CanAddManual: true, IntervalSeconds: 30}
}
func (hangProvider) Instance(map[string]string, Env) (Instance, error) { return &hangInstance{}, nil }

type hangInstance struct{}

func (*hangInstance) Scan(context.Context) ([]Candidate, error) { return nil, nil }
func (*hangInstance) Poll(context.Context, Device) (Reading, error) {
	<-hangRelease
	return Reading{}, nil
}
func (*hangInstance) PollAll(context.Context, []Device) (map[string]Reading, error) {
	<-hangRelease
	return nil, nil
}
func (*hangInstance) Close() {}

func init() { Register(hangProvider{}) }

// A batch read that never returns must not stop the poll cycle: the cycle
// waits for every batch, so before the fix nothing was polled again after it.
// The stuck device is reported offline with the reason, and the cycle returns
// at the batch deadline.
func TestHangingBatchDoesNotStopPolling(t *testing.T) {
	old := batchTimeout
	batchTimeout = 100 * time.Millisecond
	hangRelease = make(chan struct{})
	t.Cleanup(func() {
		batchTimeout = old
		close(hangRelease)
	})

	m := newTestManager(t)
	ctx := context.Background()
	inst, err := m.AddInstance(ctx, "test-hang", "Bridge", nil)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := m.AddDevice(ctx, inst.ID, Candidate{Address: "1.2.3.4"}, "Woonkamer")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() { m.pollDue(ctx, true, ""); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the poll cycle waited for a read that never returned")
	}

	m.mu.Lock()
	v, ok := m.latest[dev.ID]
	m.mu.Unlock()
	if !ok {
		t.Fatal("the stuck device has no reading at all")
	}
	if v.Reading == nil {
		t.Fatal("the stuck device has no reading")
	}
	if v.Reading.Online {
		t.Error("the stuck device is reported online")
	}
	if v.Reading.Err == "" {
		t.Error("the stuck device has no reason for being offline")
	}
}
