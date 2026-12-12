package hkontroller

import (
	"bufio"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request without a connection fails instead of crashing on nil.
func TestRequestWithoutConnectionFails(t *testing.T) {
	d := &Device{httpc: &http.Client{}}
	req, _ := http.NewRequest(http.MethodGet, "http://bridge/accessories", nil)
	if _, err := d.doRequest(req); err == nil {
		t.Fatal("doRequest without a connection: no error")
	}
	if _, err := newRoundTripper(d).RoundTrip(req); err != errNoConn {
		t.Fatalf("RoundTrip without a connection: %v, want errNoConn", err)
	}
}

// The crash of 12-12-2026: while a request waited for its answer, a close
// from another goroutine cleared the device's connection (d.cc = nil), and
// the request then dereferenced nil. It must fail with an error instead.
func TestConnectionClearedDuringRequest(t *testing.T) {
	client, bridge := net.Pipe()
	d := &Device{}
	d.cc = newConn(client)
	d.httpc = &http.Client{Transport: newRoundTripper(d)}

	go func() {
		// the bridge reads the request, then the connection is dropped and
		// cleared before an answer comes
		_, _ = http.ReadRequest(bufio.NewReader(bridge))
		d.cc = nil
		bridge.Close()
	}()
	req, _ := http.NewRequest(http.MethodGet, "http://bridge/accessories", nil)
	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("panic: %v", p)
			}
		}()
		_, err := d.httpc.Transport.RoundTrip(req)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("request succeeded on a dropped connection")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request did not return")
	}
}

// A background reader that stops after a reconnect belongs to the old
// connection: it must not close the device's new one.
func TestStaleBackgroundReaderKeepsNewConnection(t *testing.T) {
	old, oldPeer := net.Pipe()
	cur, curPeer := net.Pipe()
	defer curPeer.Close()
	d := &Device{}
	d.cc = newConn(old)
	d.startBackgroundRead()

	next := newConn(cur)
	d.cc = next
	oldPeer.Close() // the old reader stops now

	time.Sleep(200 * time.Millisecond)
	if d.cc != next || next.closed {
		t.Fatal("the stale reader closed the new connection")
	}
}
