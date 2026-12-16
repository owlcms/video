package camerabridge

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Errors returned to viewers of a feed.
var (
	// ErrCapacity means the feed already serves the maximum number of viewers.
	ErrCapacity = errors.New("camerabridge: viewer limit reached")
	// ErrClosed means the feed or the subscription has ended.
	ErrClosed = errors.New("camerabridge: feed closed")
	// ErrOverflow means the viewer fell behind and was detached.
	ErrOverflow = errors.New("camerabridge: viewer too slow")
	// ErrIdle means the feed delivered nothing for the idle interval.
	ErrIdle = errors.New("camerabridge: no data")
)

const maxDatagram = 65535

// Counters are the health indicators of a feed. They are cumulative since the
// feed was opened.
type Counters struct {
	Datagrams  uint64 `json:"datagrams"`
	Bytes      uint64 `json:"bytes"`
	Invalid    uint64 `json:"invalid"`
	Gaps       uint64 `json:"continuityGaps"`
	Overflows  uint64 `json:"overflows"`
	ReadErrors uint64 `json:"readErrors"`
}

// Feed is one running camera: a private loopback UDP socket fed by FFmpeg, a
// reader that drains it for the lifetime of the camera, and the viewers
// currently attached.
type Feed struct {
	registry *Registry
	source   Source
	key      string
	conn     *net.UDPConn
	port     int

	datagrams, bytes, invalid, gaps, overflows, readErrors atomic.Uint64

	subMu       sync.Mutex
	subscribers map[*Subscription]struct{}

	closeOnce  sync.Once
	done       chan struct{}
	readerDone chan struct{}
	errMu      sync.Mutex
	err        error

	logMu      sync.Mutex
	lastLogged map[string]time.Time
}

// Port is the loopback UDP port FFmpeg must send to.
func (f *Feed) Port() int { return f.port }

// Source describes the camera behind the feed.
func (f *Feed) Source() Source { return f.source }

// Done is closed when the feed ends.
func (f *Feed) Done() <-chan struct{} { return f.done }

// Err is the reason the feed ended, or nil while it runs or after a plain Close.
func (f *Feed) Err() error {
	f.errMu.Lock()
	defer f.errMu.Unlock()
	return f.err
}

// Counters returns the current health counters.
func (f *Feed) Counters() Counters {
	return Counters{
		Datagrams:  f.datagrams.Load(),
		Bytes:      f.bytes.Load(),
		Invalid:    f.invalid.Load(),
		Gaps:       f.gaps.Load(),
		Overflows:  f.overflows.Load(),
		ReadErrors: f.readErrors.Load(),
	}
}

// Viewers is the number of viewers currently attached.
func (f *Feed) Viewers() int {
	f.subMu.Lock()
	defer f.subMu.Unlock()
	return len(f.subscribers)
}

// Close ends the feed, detaches every viewer and releases the socket. It is
// idempotent, accepts a nil feed and removes only this instance from the registry.
func (f *Feed) Close() {
	if f == nil {
		return
	}
	f.finish(nil)
	<-f.readerDone
}

// finish ends the feed without waiting for the reader, so the reader itself can
// call it.
func (f *Feed) finish(reason error) {
	f.closeOnce.Do(func() {
		f.errMu.Lock()
		f.err = reason
		f.errMu.Unlock()
		close(f.done)
		f.conn.Close()
		f.registry.remove(f)

		f.subMu.Lock()
		subscribers := f.subscribers
		f.subscribers = nil
		f.subMu.Unlock()
		for subscription := range subscribers {
			subscription.end(ErrClosed)
		}
		if reason != nil {
			f.registry.warnf("Camera bridge %s (output port %d) stopped: %v", f.source.ShortID, f.source.OutputPort, reason)
		} else {
			f.registry.infof("Camera bridge %s (output port %d) stopped", f.source.ShortID, f.source.OutputPort)
		}
	})
}

// logLimited logs at most once per interval for a given kind of message.
func (f *Feed) logLimited(kind string, format string, args ...any) {
	const interval = 10 * time.Second
	f.logMu.Lock()
	now := time.Now()
	if last, ok := f.lastLogged[kind]; ok && now.Sub(last) < interval {
		f.logMu.Unlock()
		return
	}
	f.lastLogged[kind] = now
	f.logMu.Unlock()
	f.registry.warnf(format, args...)
}

// run drains the socket until the feed ends. Datagrams are forwarded as they
// arrived: no demuxing, no reordering.
func (f *Feed) run() {
	defer close(f.readerDone)
	buffer := make([]byte, maxDatagram)
	tracker := newContinuityTracker()
	var reportedGaps, reportedInvalid uint64
	for {
		n, err := f.conn.Read(buffer)
		if err != nil {
			select {
			case <-f.done:
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			f.readErrors.Add(1)
			f.finish(fmt.Errorf("reading loopback socket: %w", err))
			return
		}
		datagram := buffer[:n]
		if !validTS(datagram) {
			f.invalid.Add(1)
			if total := f.invalid.Load(); total != reportedInvalid {
				reportedInvalid = total
				f.logLimited("invalid", "Camera bridge %s (output port %d): dropped %d datagrams that are not MPEG-TS", f.source.ShortID, f.source.OutputPort, total)
			}
			continue
		}
		f.datagrams.Add(1)
		f.bytes.Add(uint64(n))
		if gaps := tracker.observe(datagram); gaps > 0 {
			f.gaps.Add(uint64(gaps))
			if total := f.gaps.Load(); total != reportedGaps {
				reportedGaps = total
				f.logLimited("gaps", "Camera bridge %s (output port %d): %d continuity gaps so far", f.source.ShortID, f.source.OutputPort, total)
			}
		}
		f.broadcast(datagram)
	}
}

// broadcast copies the datagram once and offers it to every viewer. A viewer
// whose queue is full is detached; the others are unaffected. No network write
// happens here.
func (f *Feed) broadcast(datagram []byte) {
	f.subMu.Lock()
	if len(f.subscribers) == 0 {
		f.subMu.Unlock()
		return
	}
	payload := append([]byte(nil), datagram...)
	var slow []*Subscription
	for subscription := range f.subscribers {
		if !subscription.offer(payload) {
			slow = append(slow, subscription)
		}
	}
	for _, subscription := range slow {
		delete(f.subscribers, subscription)
	}
	f.subMu.Unlock()

	for _, subscription := range slow {
		f.overflows.Add(1)
		subscription.end(ErrOverflow)
		f.logLimited("overflow", "Camera bridge %s (output port %d): viewer detached after exceeding %d bytes of backlog", f.source.ShortID, f.source.OutputPort, f.registry.opts.QueueBytes)
	}
}

// Subscribe attaches a viewer. The viewer receives the bytes that arrive after
// this call.
func (f *Feed) Subscribe() (*Subscription, error) {
	f.subMu.Lock()
	defer f.subMu.Unlock()
	if f.subscribers == nil {
		return nil, ErrClosed
	}
	if len(f.subscribers) >= f.registry.opts.MaxViewers {
		return nil, ErrCapacity
	}
	subscription := &Subscription{
		feed:  f,
		limit: f.registry.opts.QueueBytes,
		wake:  make(chan struct{}, 1),
	}
	f.subscribers[subscription] = struct{}{}
	return subscription, nil
}

// Subscription is one viewer's bounded queue of datagrams.
type Subscription struct {
	feed  *Feed
	limit int
	wake  chan struct{}

	mu     sync.Mutex
	queue  [][]byte
	queued int
	err    error
}

// offer queues the payload and reports false when the viewer is too far behind.
func (s *Subscription) offer(payload []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return true
	}
	if s.queued > 0 && s.queued+len(payload) > s.limit {
		return false
	}
	s.queue = append(s.queue, payload)
	s.queued += len(payload)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return true
}

// end stops the subscription; queued data is discarded.
func (s *Subscription) end(reason error) {
	s.mu.Lock()
	if s.err == nil {
		s.err = reason
		s.queue = nil
		s.queued = 0
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close detaches the viewer. It is safe to call more than once.
func (s *Subscription) Close() {
	s.feed.subMu.Lock()
	if s.feed.subscribers != nil {
		delete(s.feed.subscribers, s)
	}
	s.feed.subMu.Unlock()
	s.end(ErrClosed)
}

// Next waits for data and returns every datagram queued so far, in order. It
// returns ErrIdle if nothing arrives within idle (when positive), the context
// error if ctx ends, and ErrOverflow or ErrClosed when the viewer is detached.
func (s *Subscription) Next(ctx context.Context, idle time.Duration) ([][]byte, error) {
	var timer *time.Timer
	var timeout <-chan time.Time
	if idle > 0 {
		timer = time.NewTimer(idle)
		defer timer.Stop()
		timeout = timer.C
	}
	for {
		s.mu.Lock()
		if s.err != nil {
			err := s.err
			s.mu.Unlock()
			return nil, err
		}
		if len(s.queue) > 0 {
			batch := s.queue
			s.queue = nil
			s.queued = 0
			s.mu.Unlock()
			return batch, nil
		}
		s.mu.Unlock()

		select {
		case <-s.wake:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout:
			return nil, ErrIdle
		}
	}
}
