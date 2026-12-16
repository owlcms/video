package camerabridge

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// tsDatagram builds a datagram of packets on one PID with consecutive
// continuity counters starting at cc. The first payload byte holds marker.
func tsDatagram(pid int, cc int, packets int, marker byte) []byte {
	out := make([]byte, 0, packets*TSPacketSize)
	for i := 0; i < packets; i++ {
		packet := make([]byte, TSPacketSize)
		packet[0] = tsSyncByte
		packet[1] = byte(pid >> 8 & 0x1F)
		packet[2] = byte(pid)
		packet[3] = 0x10 | byte((cc+i)&0x0F)
		packet[4] = marker
		out = append(out, packet...)
	}
	return out
}

func TestValidTS(t *testing.T) {
	good := tsDatagram(0x100, 0, 7, 1)
	if !validTS(good) {
		t.Fatal("valid datagram rejected")
	}
	if !validTS(good[:TSPacketSize]) {
		t.Fatal("short final datagram of one packet rejected")
	}
	if validTS(nil) || validTS(good[:100]) || validTS(good[:TSPacketSize+1]) {
		t.Fatal("datagram that is not a multiple of 188 accepted")
	}
	bad := append([]byte(nil), good...)
	bad[3*TSPacketSize] = 0
	if validTS(bad) {
		t.Fatal("datagram with a missing sync byte accepted")
	}
}

func TestContinuityTrackerCountsGaps(t *testing.T) {
	tracker := newContinuityTracker()
	if gaps := tracker.observe(tsDatagram(0x100, 0, 7, 1)); gaps != 0 {
		t.Fatalf("first datagram gaps = %d, want 0", gaps)
	}
	if gaps := tracker.observe(tsDatagram(0x100, 7, 7, 2)); gaps != 0 {
		t.Fatalf("consecutive datagram gaps = %d, want 0", gaps)
	}
	// Counters wrap at 16; skipping one datagram (7 packets) is one gap.
	if gaps := tracker.observe(tsDatagram(0x100, 14+7, 7, 3)); gaps != 1 {
		t.Fatalf("lost datagram gaps = %d, want 1", gaps)
	}
	// Another PID is tracked independently.
	if gaps := tracker.observe(tsDatagram(0x101, 9, 2, 4)); gaps != 0 {
		t.Fatalf("new PID gaps = %d, want 0", gaps)
	}
}

func TestContinuityTrackerIgnoresNullPacketsAndDiscontinuities(t *testing.T) {
	tracker := newContinuityTracker()
	tracker.observe(tsDatagram(0x100, 0, 1, 0))
	if gaps := tracker.observe(tsDatagram(tsNullPID, 5, 3, 0)); gaps != 0 {
		t.Fatalf("null packets gaps = %d, want 0", gaps)
	}
	jump := tsDatagram(0x100, 9, 1, 0)
	jump[3] = 0x30 | 9 // adaptation field and payload
	jump[4] = 1        // adaptation field length
	jump[5] = 0x80     // discontinuity indicator
	if gaps := tracker.observe(jump); gaps != 0 {
		t.Fatalf("announced discontinuity gaps = %d, want 0", gaps)
	}
}

func newTestRegistry(opts Options) *Registry {
	registry := NewRegistry(opts)
	registry.SetEnabled(true)
	return registry
}

func sendTo(t *testing.T, feed *Feed, datagrams ...[]byte) {
	t.Helper()
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: feed.Port()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, datagram := range datagrams {
		if _, err := conn.Write(datagram); err != nil {
			t.Fatal(err)
		}
	}
}

func readN(t *testing.T, subscription *Subscription, size int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var got []byte
	for len(got) < size {
		batch, err := subscription.Next(ctx, 0)
		if err != nil {
			t.Fatalf("Next() after %d of %d bytes: %v", len(got), size, err)
		}
		for _, chunk := range batch {
			got = append(got, chunk...)
		}
	}
	return got
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTwoViewersReceiveMatchingOrderedBytes(t *testing.T) {
	registry := newTestRegistry(Options{})
	feed, err := registry.Open(Source{ShortID: "C1", OutputPort: 9001}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	first, err := feed.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := feed.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	var sent []byte
	var datagrams [][]byte
	for i := 0; i < 50; i++ {
		datagram := tsDatagram(0x100, i*7, 7, byte(i))
		datagrams = append(datagrams, datagram)
		sent = append(sent, datagram...)
	}
	// A short final datagram is forwarded as is.
	short := tsDatagram(0x100, 50*7, 1, 99)
	datagrams = append(datagrams, short)
	sent = append(sent, short...)
	sendTo(t, feed, datagrams...)

	for name, subscription := range map[string]*Subscription{"first": first, "second": second} {
		if got := readN(t, subscription, len(sent)); !bytes.Equal(got, sent) {
			t.Fatalf("%s viewer received different bytes (%d, want %d)", name, len(got), len(sent))
		}
	}
	if counters := feed.Counters(); counters.Gaps != 0 || counters.Invalid != 0 || counters.Datagrams != 51 {
		t.Fatalf("counters = %+v", counters)
	}
}

func TestInvalidDatagramsAreDroppedAndCounted(t *testing.T) {
	registry := newTestRegistry(Options{})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	subscription, _ := feed.Subscribe()
	defer subscription.Close()

	good := tsDatagram(0x100, 0, 7, 1)
	sendTo(t, feed, []byte("not transport stream"), good)
	if got := readN(t, subscription, len(good)); !bytes.Equal(got, good) {
		t.Fatal("valid datagram altered")
	}
	waitFor(t, "invalid count", func() bool { return feed.Counters().Invalid == 1 })
}

func TestSlowViewerIsEvictedWithoutDelayingFastViewer(t *testing.T) {
	const datagramBytes = 7 * TSPacketSize
	registry := newTestRegistry(Options{QueueBytes: 4 * datagramBytes})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	fast, _ := feed.Subscribe()
	defer fast.Close()
	slow, _ := feed.Subscribe()
	defer slow.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i := 0; i < 12; i++ {
		sendTo(t, feed, tsDatagram(0x100, i*7, 7, byte(i)))
		// The fast viewer keeps up; the slow one never reads.
		if _, err := fast.Next(ctx, 0); err != nil {
			t.Fatalf("fast viewer failed at datagram %d: %v", i, err)
		}
	}
	if _, err := slow.Next(ctx, 0); !errors.Is(err, ErrOverflow) {
		t.Fatalf("slow viewer error = %v, want ErrOverflow", err)
	}
	if feed.Viewers() != 1 {
		t.Fatalf("viewers = %d, want only the fast one", feed.Viewers())
	}
	if feed.Counters().Overflows != 1 {
		t.Fatalf("overflows = %d, want 1", feed.Counters().Overflows)
	}
}

func TestViewerLimit(t *testing.T) {
	registry := newTestRegistry(Options{MaxViewers: 2})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	a, _ := feed.Subscribe()
	b, _ := feed.Subscribe()
	if _, err := feed.Subscribe(); !errors.Is(err, ErrCapacity) {
		t.Fatalf("third viewer error = %v, want ErrCapacity", err)
	}
	a.Close()
	c, err := feed.Subscribe()
	if err != nil {
		t.Fatalf("viewer after a departure: %v", err)
	}
	b.Close()
	c.Close()
}

func TestNextHonorsContextAndIdleInterval(t *testing.T) {
	registry := newTestRegistry(Options{})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	subscription, _ := feed.Subscribe()
	defer subscription.Close()

	if _, err := subscription.Next(context.Background(), 30*time.Millisecond); !errors.Is(err, ErrIdle) {
		t.Fatalf("silent source error = %v, want ErrIdle", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := subscription.Next(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled error = %v, want context.Canceled", err)
	}
}

func TestCloseEndsViewersAndOnlyRemovesItself(t *testing.T) {
	registry := newTestRegistry(Options{})
	registry.SetSources([]Source{{ShortID: "C1"}})
	old, err := registry.Open(Source{ShortID: "C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Open(Source{ShortID: "c1"}, nil); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate Open error = %v, want ErrDuplicate", err)
	}
	subscription, _ := old.Subscribe()
	old.Close()
	if _, err := subscription.Next(context.Background(), 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("viewer error after Close = %v, want ErrClosed", err)
	}
	if _, status := registry.Lookup("C1"); status != StatusStopped {
		t.Fatalf("status after Close = %v, want stopped", status)
	}

	replacement, err := registry.Open(Source{ShortID: "C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	old.Close() // a late cleanup of the old instance must not unpublish the new one
	if feed, status := registry.Lookup("c1"); status != StatusLive || feed != replacement {
		t.Fatalf("Lookup after stale Close = %v, %v", feed, status)
	}
}

func TestLookupStatuses(t *testing.T) {
	registry := NewRegistry(Options{})
	registry.SetSources([]Source{{ShortID: "C1"}, {ShortID: "R1"}, {ShortID: "Dup"}, {ShortID: "dup"}})
	if _, status := registry.Lookup("C1"); status != StatusUnknown {
		t.Fatalf("disabled bridge status = %v, want unknown", status)
	}
	registry.SetEnabled(true)
	for id, want := range map[string]Status{"C1": StatusStopped, "r1": StatusStopped, "DUP": StatusConflict, "nope": StatusUnknown} {
		if _, status := registry.Lookup(id); status != want {
			t.Fatalf("Lookup(%q) = %v, want %v", id, status, want)
		}
	}
}

func TestListShowsStatesWithoutPrivateAddress(t *testing.T) {
	registry := newTestRegistry(Options{})
	registry.SetSources([]Source{
		{ShortID: "C2", Name: "Right", OutputPort: 9002},
		{ShortID: "C1", Name: "Left", OutputPort: 9001},
		{ShortID: "X", OutputPort: 9003},
		{ShortID: "x", OutputPort: 9004},
	})
	feed, _ := registry.Open(Source{ShortID: "C1", Name: "Left", OutputPort: 9001}, nil)
	defer feed.Close()

	infos := registry.List()
	if len(infos) != 4 || infos[0].ShortID != "C1" || infos[1].ShortID != "C2" {
		t.Fatalf("List() = %+v", infos)
	}
	if infos[0].State != StateLive || infos[1].State != StateStopped || infos[2].State != StateConflict || infos[3].State != StateConflict {
		t.Fatalf("states = %v %v %v %v", infos[0].State, infos[1].State, infos[2].State, infos[3].State)
	}
	if infos[0].PagePath != "/camera/C1" || infos[0].StreamPath != "/api/cameras/stream/C1" || infos[0].OutputPort != 9001 {
		t.Fatalf("paths = %+v", infos[0])
	}
}

func TestOpenAvoidsConfiguredPorts(t *testing.T) {
	registry := newTestRegistry(Options{})
	avoid := make([]int, 0, 65535)
	for port := 1; port <= 65535; port++ {
		avoid = append(avoid, port)
	}
	if _, err := registry.Open(Source{ShortID: "C1"}, avoid); !errors.Is(err, ErrNoPort) {
		t.Fatalf("Open() with every port avoided = %v, want ErrNoPort", err)
	}
	if _, status := registry.Lookup("C1"); status != StatusUnknown {
		t.Fatal("failed Open published a feed")
	}
}

func TestCloseViewersKeepsFeedRunning(t *testing.T) {
	registry := newTestRegistry(Options{})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	subscription, _ := feed.Subscribe()
	registry.CloseViewers()
	if _, err := subscription.Next(context.Background(), 0); !errors.Is(err, ErrClosed) {
		t.Fatalf("viewer error = %v, want ErrClosed", err)
	}
	select {
	case <-feed.Done():
		t.Fatal("CloseViewers stopped the feed")
	default:
	}
	if _, err := feed.Subscribe(); err != nil {
		t.Fatalf("Subscribe after CloseViewers: %v", err)
	}
}

func TestFeedDrainsWithoutViewers(t *testing.T) {
	registry := newTestRegistry(Options{})
	feed, _ := registry.Open(Source{ShortID: "C1"}, nil)
	defer feed.Close()
	for i := 0; i < 20; i++ {
		sendTo(t, feed, tsDatagram(0x100, i*7, 7, 0))
	}
	waitFor(t, "datagrams drained", func() bool { return feed.Counters().Datagrams == 20 })
}
