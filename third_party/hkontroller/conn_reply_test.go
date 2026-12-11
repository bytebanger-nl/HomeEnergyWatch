package hkontroller

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

// A reply that arrives after its request has given up must neither block the
// reader nor panic; the old code closed the channel the reader was sending on.
func TestLateReplyAfterRequestGaveUpDoesNotPanic(t *testing.T) {
	c := newConn(nil)
	reply := newPendingReply()
	c.setPending(reply)
	c.setPending(nil) // the request returned (timeout or cancel)

	done := make(chan struct{})
	go func() {
		c.deliver(&http.Response{StatusCode: 200}, nil)
		c.deliver(nil, errTest)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("deliver blocked after the request gave up")
	}
}

// Replies and read errors reach the request that is waiting, and only it.
func TestReplyReachesThePendingRequest(t *testing.T) {
	c := newConn(nil)
	reply := newPendingReply()
	c.setPending(reply)
	c.deliver(&http.Response{StatusCode: 201}, nil)
	if res := <-reply.response; res.StatusCode != 201 {
		t.Fatalf("got status %d, want 201", res.StatusCode)
	}
	c.deliver(nil, errTest)
	if err := <-reply.resError; err != errTest {
		t.Fatalf("got %v, want errTest", err)
	}
}

// Requests and the reader race on the pending slot; under -race this must be clean.
func TestPendingSlotIsSafeUnderConcurrency(t *testing.T) {
	c := newConn(nil)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			p := newPendingReply()
			c.setPending(p)
			c.setPending(nil)
		}()
		go func() {
			defer wg.Done()
			c.deliver(&http.Response{StatusCode: 200}, nil)
		}()
	}
	wg.Wait()
}

var errTest = &testErr{}

type testErr struct{}

func (*testErr) Error() string { return "test error" }
