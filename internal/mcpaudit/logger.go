package mcpaudit

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxBytes     int64 = 10 * 1024 * 1024
	defaultMaxBackups         = 5
	defaultQueueSize          = 512
	defaultFlushTimeout       = 3 * time.Second
	maxBatchSize              = 64
)

// Options configures the private JSONL MCP audit logger.
type Options struct {
	Path          string
	MaxBytes      int64
	MaxBackups    int
	NoBackups     bool
	QueueSize     int
	MaxFieldBytes int
	FlushTimeout  time.Duration
}

// Stats reports non-blocking runtime counters for diagnostics and tests.
type Stats struct {
	Written   int64
	Dropped   int64
	Errors    int64
	Rotations int64
}

type queueItem struct {
	event *Event
	flush chan struct{}
}

// Logger writes sanitized MCP tools/call audit records asynchronously to a private JSONL file.
type Logger struct {
	filePath      string
	lockPath      string
	maxBytes      int64
	maxBackups    int
	maxFieldBytes int
	flushTimeout  time.Duration
	pid           int

	ch      chan queueItem
	done    chan struct{}
	closeMu sync.RWMutex
	closed  atomic.Bool

	written   atomic.Int64
	dropped   atomic.Int64
	errors    atomic.Int64
	rotations atomic.Int64
}

// New constructs and starts an audit Logger. Returns nil if Path is blank (disabled).
func New(opts Options) *Logger {
	filePath, lockPath, enabled := ResolvePath(opts.Path)
	if !enabled {
		return nil
	}

	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}

	maxBackups := opts.MaxBackups
	if opts.NoBackups {
		maxBackups = 0
	} else if maxBackups <= 0 {
		maxBackups = defaultMaxBackups
	}

	queueSize := opts.QueueSize
	if queueSize <= 0 {
		queueSize = defaultQueueSize
	}

	maxFieldBytes := opts.MaxFieldBytes
	if maxFieldBytes <= 0 {
		maxFieldBytes = defaultMaxFieldBytes
	}

	flushTimeout := opts.FlushTimeout
	if flushTimeout <= 0 {
		flushTimeout = defaultFlushTimeout
	}

	l := &Logger{
		filePath:      filePath,
		lockPath:      lockPath,
		maxBytes:      maxBytes,
		maxBackups:    maxBackups,
		maxFieldBytes: maxFieldBytes,
		flushTimeout:  flushTimeout,
		pid:           os.Getpid(),
		ch:            make(chan queueItem, queueSize),
		done:          make(chan struct{}),
	}
	go l.loop()
	return l
}

// FilePath returns the resolved JSONL file path, or "" when nil.
func (l *Logger) FilePath() string {
	if l == nil {
		return ""
	}
	return l.filePath
}

// Record enqueues an audit event without blocking the MCP request path.
func (l *Logger) Record(ev Event) bool {
	if l == nil {
		return false
	}
	l.closeMu.RLock()
	defer l.closeMu.RUnlock()
	if l.closed.Load() {
		return false
	}

	evCopy := ev
	if len(ev.RawArguments) > 0 {
		evCopy.RawArguments = bytes.Clone(ev.RawArguments)
	}
	if len(ev.StructuredRawJSON) > 0 {
		evCopy.StructuredRawJSON = bytes.Clone(ev.StructuredRawJSON)
	}
	if len(ev.Content) > 0 {
		evCopy.Content = append([]ContentSnapshot(nil), ev.Content...)
	}

	select {
	case l.ch <- queueItem{event: &evCopy}:
		return true
	default:
		l.dropped.Add(1)
		return false
	}
}

// Flush waits until all previously enqueued events have been processed or ctx expires.
func (l *Logger) Flush(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), l.flushTimeout)
		defer cancel()
	}

	ack := make(chan struct{})
	l.closeMu.RLock()
	if l.closed.Load() {
		l.closeMu.RUnlock()
		select {
		case <-l.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case l.ch <- queueItem{flush: ack}:
		l.closeMu.RUnlock()
	case <-ctx.Done():
		l.closeMu.RUnlock()
		return ctx.Err()
	}

	select {
	case <-ack:
		return nil
	case <-l.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting new events and waits up to FlushTimeout for pending events to flush.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.closeMu.Lock()
	if !l.closed.Swap(true) {
		close(l.ch)
	}
	l.closeMu.Unlock()

	timer := time.NewTimer(l.flushTimeout)
	defer timer.Stop()
	select {
	case <-l.done:
		return nil
	case <-timer.C:
		return context.DeadlineExceeded
	}
}

// Stats returns a snapshot of logger counters.
func (l *Logger) Stats() Stats {
	if l == nil {
		return Stats{}
	}
	return Stats{
		Written:   l.written.Load(),
		Dropped:   l.dropped.Load(),
		Errors:    l.errors.Load(),
		Rotations: l.rotations.Load(),
	}
}

func (l *Logger) loop() {
	defer close(l.done)

	batch := make([]queueItem, 0, maxBatchSize)
	for first, ok := <-l.ch; ok; first, ok = <-l.ch {
		batch = append(batch[:0], first)
	drain:
		for len(batch) < maxBatchSize {
			select {
			case next, more := <-l.ch:
				if !more {
					break drain
				}
				batch = append(batch, next)
			default:
				break drain
			}
		}
		l.processBatch(batch)
		clear(batch)
	}
}

func (l *Logger) processBatch(batch []queueItem) {
	lines := make([][]byte, 0, len(batch))
	flushes := make([]chan struct{}, 0, 2)

	for _, item := range batch {
		if item.flush != nil {
			flushes = append(flushes, item.flush)
			continue
		}
		if item.event == nil {
			continue
		}
		rec := buildAuditRecord(*item.event, l.pid, l.maxFieldBytes)
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(rec); err != nil {
			l.errors.Add(1)
			continue
		}
		lines = append(lines, buf.Bytes())
	}

	if len(lines) > 0 {
		rotations, err := writeBatchLocked(l.filePath, l.lockPath, lines, l.maxBytes, l.maxBackups)
		if rotations > 0 {
			l.rotations.Add(rotations)
		}
		if err != nil {
			l.errors.Add(1)
		} else {
			l.written.Add(int64(len(lines)))
		}
	}

	for _, ack := range flushes {
		close(ack)
	}
}
