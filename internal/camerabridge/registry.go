// Package camerabridge exposes running cameras to HTTP viewers. FFmpeg sends
// each camera's MPEG-TS to a private loopback UDP socket; the bridge drains it
// continuously and fans the bytes out to the viewers of that camera, without
// ever blocking capture.
package camerabridge

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultReadBufferBytes is the socket receive buffer requested for each
	// feed. Loopback UDP drops silently when the reader falls behind, and
	// keyframes arrive in bursts. Linux caps the value at net.core.rmem_max.
	DefaultReadBufferBytes = 4 << 20
	// DefaultQueueBytes bounds each viewer's backlog: about four seconds at
	// 8 Mbps. It is a backlog limit, not a playback delay.
	DefaultQueueBytes = 4 << 20
	// DefaultMaxViewers is the viewer limit per camera.
	DefaultMaxViewers = 16

	maxPortAttempts = 16
)

// Errors returned when opening a feed.
var (
	// ErrDuplicate means a feed is already active for the short ID.
	ErrDuplicate = errors.New("camerabridge: short ID already has an active feed")
	// ErrNoPort means no free loopback port could be bound.
	ErrNoPort = errors.New("camerabridge: no usable loopback port")
)

// Logger is the subset of *log.Logger the bridge uses.
type Logger interface {
	Printf(format string, args ...any)
}

// Options are the built-in limits. Zero values select the defaults; tests
// lower them.
type Options struct {
	ReadBufferBytes int
	QueueBytes      int
	MaxViewers      int
	Info            Logger
	Warn            Logger
}

// Source describes one configured camera.
type Source struct {
	ShortID    string `json:"shortId"`
	Name       string `json:"name"`
	OutputPort int    `json:"outputPort"`
	Codec      string `json:"codec,omitempty"`
	Resolution string `json:"resolution,omitempty"`
}

// State is where a feed stands, as shown in the listing.
type State string

const (
	StateLive     State = "live"
	StateStopped  State = "stopped"
	StateConflict State = "conflict"
)

// Lookup outcomes for a short ID.
type Status int

const (
	// StatusUnknown means the short ID is not a camera, or the bridge is off.
	StatusUnknown Status = iota
	// StatusConflict means several configured cameras share the short ID.
	StatusConflict
	// StatusStopped means the camera is known but has no active feed.
	StatusStopped
	// StatusLive means the feed is active.
	StatusLive
)

// FeedInfo is one entry of the feed listing. It never contains the private
// loopback address.
type FeedInfo struct {
	Source
	State      State    `json:"state"`
	Viewers    int      `json:"viewers"`
	Counters   Counters `json:"counters"`
	PagePath   string   `json:"pagePath"`
	StreamPath string   `json:"streamPath"`
}

// Registry maps short IDs (case-insensitive) to the current feed instance. The
// Cameras lifecycle owns the feeds; HTTP only looks them up.
type Registry struct {
	opts    Options
	enabled atomic.Bool

	mu      sync.RWMutex
	feeds   map[string]*Feed
	sources []Source
}

// NewRegistry creates an empty registry. The bridge is disabled until
// SetEnabled(true).
func NewRegistry(opts Options) *Registry {
	if opts.ReadBufferBytes <= 0 {
		opts.ReadBufferBytes = DefaultReadBufferBytes
	}
	if opts.QueueBytes <= 0 {
		opts.QueueBytes = DefaultQueueBytes
	}
	if opts.MaxViewers <= 0 {
		opts.MaxViewers = DefaultMaxViewers
	}
	return &Registry{opts: opts, feeds: make(map[string]*Feed)}
}

// SetEnabled switches the bridge on or off for HTTP viewers.
func (r *Registry) SetEnabled(enabled bool) { r.enabled.Store(enabled) }

// Enabled reports whether the bridge serves viewers.
func (r *Registry) Enabled() bool { return r.enabled.Load() }

func (r *Registry) infof(format string, args ...any) {
	if r.opts.Info != nil {
		r.opts.Info.Printf(format, args...)
	}
}

func (r *Registry) warnf(format string, args ...any) {
	if r.opts.Warn != nil {
		r.opts.Warn.Printf(format, args...)
	}
}

func keyOf(shortID string) string { return strings.ToLower(strings.TrimSpace(shortID)) }

// SetSources records the configured cameras so the listing can show cameras
// that are not running and short IDs that conflict.
func (r *Registry) SetSources(sources []Source) {
	r.mu.Lock()
	r.sources = append([]Source(nil), sources...)
	r.mu.Unlock()
}

// Open binds a private loopback socket for the camera, starts draining it and
// publishes the feed. The caller starts FFmpeg afterwards, sending to Port(),
// and must Close the feed when the camera stops or fails to start.
//
// The port is assigned by the operating system. Since that cannot exclude
// ports, a port equal to one of avoidPorts (the configured camera output ports)
// is released and another is requested.
func (r *Registry) Open(source Source, avoidPorts []int) (*Feed, error) {
	key := keyOf(source.ShortID)
	if key == "" {
		return nil, fmt.Errorf("camerabridge: camera has no short ID")
	}
	avoid := make(map[int]struct{}, len(avoidPorts))
	for _, port := range avoidPorts {
		avoid[port] = struct{}{}
	}

	var conn *net.UDPConn
	for attempt := 0; attempt < maxPortAttempts; attempt++ {
		candidate, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return nil, fmt.Errorf("camerabridge: binding loopback socket: %w", err)
		}
		if _, clash := avoid[candidate.LocalAddr().(*net.UDPAddr).Port]; clash {
			candidate.Close()
			continue
		}
		conn = candidate
		break
	}
	if conn == nil {
		return nil, ErrNoPort
	}
	if err := conn.SetReadBuffer(r.opts.ReadBufferBytes); err != nil {
		r.warnf("Camera bridge %s: could not set a %d byte receive buffer: %v", source.ShortID, r.opts.ReadBufferBytes, err)
	}

	feed := &Feed{
		registry:    r,
		source:      source,
		key:         key,
		conn:        conn,
		port:        conn.LocalAddr().(*net.UDPAddr).Port,
		subscribers: make(map[*Subscription]struct{}),
		done:        make(chan struct{}),
		readerDone:  make(chan struct{}),
		lastLogged:  make(map[string]time.Time),
	}

	r.mu.Lock()
	if _, exists := r.feeds[key]; exists {
		r.mu.Unlock()
		conn.Close()
		return nil, ErrDuplicate
	}
	r.feeds[key] = feed
	r.mu.Unlock()

	r.infof("Camera bridge %s (output port %d) listening on a private loopback port, requested receive buffer %d bytes", source.ShortID, source.OutputPort, r.opts.ReadBufferBytes)
	go feed.run()
	return feed, nil
}

// remove unpublishes exactly this instance, never a replacement with the same
// short ID.
func (r *Registry) remove(feed *Feed) {
	r.mu.Lock()
	if r.feeds[feed.key] == feed {
		delete(r.feeds, feed.key)
	}
	r.mu.Unlock()
}

// conflicts returns the keys shared by several configured cameras. The caller
// holds r.mu.
func (r *Registry) conflicts() map[string]bool {
	counts := make(map[string]int, len(r.sources))
	for _, source := range r.sources {
		counts[keyOf(source.ShortID)]++
	}
	conflicting := make(map[string]bool)
	for key, count := range counts {
		if count > 1 {
			conflicting[key] = true
		}
	}
	return conflicting
}

// Lookup finds the feed for a short ID. The feed is non-nil only for StatusLive.
func (r *Registry) Lookup(shortID string) (*Feed, Status) {
	if !r.Enabled() {
		return nil, StatusUnknown
	}
	key := keyOf(shortID)
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.conflicts()[key] {
		return nil, StatusConflict
	}
	if feed, ok := r.feeds[key]; ok {
		return feed, StatusLive
	}
	for _, source := range r.sources {
		if keyOf(source.ShortID) == key {
			return nil, StatusStopped
		}
	}
	return nil, StatusUnknown
}

// PagePath is the browser URL path of a camera's player page.
func PagePath(shortID string) string { return "/camera/" + url.PathEscape(shortID) }

// StreamPath is the URL path of a camera's raw MPEG-TS stream.
func StreamPath(shortID string) string { return "/api/cameras/stream/" + url.PathEscape(shortID) }

// List returns every known camera, ordered by short ID.
func (r *Registry) List() []FeedInfo {
	r.mu.RLock()
	conflicting := r.conflicts()
	listed := make(map[string]bool, len(r.sources))
	infos := make([]FeedInfo, 0, len(r.sources)+len(r.feeds))
	for _, source := range r.sources {
		key := keyOf(source.ShortID)
		listed[key] = true
		info := FeedInfo{Source: source, State: StateStopped}
		switch feed := r.feeds[key]; {
		case conflicting[key]:
			info.State = StateConflict
		case feed != nil:
			info.State = StateLive
			info.Viewers = feed.Viewers()
			info.Counters = feed.Counters()
		}
		info.PagePath = PagePath(source.ShortID)
		info.StreamPath = StreamPath(source.ShortID)
		infos = append(infos, info)
	}
	for key, feed := range r.feeds {
		if listed[key] {
			continue
		}
		infos = append(infos, FeedInfo{
			Source:     feed.source,
			State:      StateLive,
			Viewers:    feed.Viewers(),
			Counters:   feed.Counters(),
			PagePath:   PagePath(feed.source.ShortID),
			StreamPath: StreamPath(feed.source.ShortID),
		})
	}
	r.mu.RUnlock()

	sort.Slice(infos, func(i, j int) bool {
		return strings.ToLower(infos[i].ShortID) < strings.ToLower(infos[j].ShortID)
	})
	return infos
}

// CloseViewers detaches every viewer of every feed without stopping the feeds.
// The server calls it at shutdown so streaming handlers end promptly.
func (r *Registry) CloseViewers() {
	r.mu.RLock()
	feeds := make([]*Feed, 0, len(r.feeds))
	for _, feed := range r.feeds {
		feeds = append(feeds, feed)
	}
	r.mu.RUnlock()

	for _, feed := range feeds {
		feed.subMu.Lock()
		subscribers := feed.subscribers
		feed.subscribers = make(map[*Subscription]struct{})
		feed.subMu.Unlock()
		for subscription := range subscribers {
			subscription.end(ErrClosed)
		}
	}
}
