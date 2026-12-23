package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/frankxiong/sc-search/internal/repo"
)

const defaultLiveCheckInterval = time.Second

func noopRelease() {}

type dbSlot struct {
	conn      *sql.DB
	info      os.FileInfo
	checkedAt atomic.Int64

	mu       sync.Mutex
	refs     int
	retired  bool
	closed   bool
	onRetire func(*sql.DB)
}

func (s *dbSlot) tryAcquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired || s.closed {
		return false
	}
	s.refs++
	return true
}

func (s *dbSlot) release() {
	s.mu.Lock()
	s.refs--
	shouldClose := s.retired && !s.closed && s.refs <= 0
	if shouldClose {
		s.closed = true
	}
	s.mu.Unlock()
	if shouldClose {
		s.finalize()
	}
}

func (s *dbSlot) retire() {
	s.mu.Lock()
	s.retired = true
	shouldClose := !s.closed && s.refs <= 0
	if shouldClose {
		s.closed = true
	}
	s.mu.Unlock()
	if shouldClose {
		s.finalize()
	}
}

func (s *dbSlot) finalize() {
	if s.onRetire != nil {
		s.onRetire(s.conn)
	}
	_ = s.conn.Close()
}

// LiveDB manages a read-only *sql.DB connection pool that transparently reopens
// when the underlying SQLite file is atomically replaced on disk (for example
// via `sc-search update --db` or `update --all` performing os.Rename over an
// open Unix fd).
type LiveDB struct {
	static     bool
	staticConn *sql.DB
	path       string

	cur           atomic.Pointer[dbSlot]
	swapMu        sync.Mutex
	closed        bool
	checkInterval atomic.Int64
	onRetire      func(*sql.DB)
}

// WrapStatic adapts a caller-owned *sql.DB (including nil or in-memory test
// fixtures) to the LiveDB interface without taking ownership of closing it.
func WrapStatic(conn *sql.DB) *LiveDB {
	return &LiveDB{static: true, staticConn: conn}
}

// OpenLiveReadOnly opens path in read-only mode and watches for file
// replacements on subsequent Acquire calls.
func OpenLiveReadOnly(path string) (*LiveDB, error) {
	if path == "" {
		return nil, fmt.Errorf("db: empty read-only path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("database missing: %s", abs)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("database path is a directory: %s", abs)
	}
	conn, err := openPinnedReadOnly(abs)
	if err != nil {
		return nil, err
	}
	l := &LiveDB{path: abs}
	l.checkInterval.Store(int64(defaultLiveCheckInterval))
	slot := &dbSlot{conn: conn, info: info}
	slot.checkedAt.Store(time.Now().UnixNano())
	l.cur.Store(slot)
	return l, nil
}

// OpenLiveForRead resolves the knowledge DB path using contract D priority and
// returns an auto-reloading read-only handle.
func OpenLiveForRead(repoRoot string) (*LiveDB, error) {
	path := repo.ResolveDBPath(repoRoot)
	if path == "" {
		return nil, fmt.Errorf("db: no database path; set SC_SEARCH_DB or run: sc-search install")
	}
	return OpenLiveReadOnly(path)
}

// SetCheckInterval overrides the stat throttle interval (0 disables throttling,
// useful in tests).
func (l *LiveDB) SetCheckInterval(d time.Duration) {
	if l == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	l.checkInterval.Store(int64(d))
}

// SetOnRetire registers a callback invoked right before a swapped-out *sql.DB
// is closed (e.g. to drop cached in-memory search/overlay snapshots).
func (l *LiveDB) SetOnRetire(fn func(*sql.DB)) {
	if l == nil || l.static {
		return
	}
	l.swapMu.Lock()
	defer l.swapMu.Unlock()
	l.onRetire = fn
	if slot := l.cur.Load(); slot != nil {
		slot.mu.Lock()
		slot.onRetire = fn
		slot.mu.Unlock()
	}
}

// Path returns the watched SQLite file path (empty for static handles).
func (l *LiveDB) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Acquire returns the current *sql.DB and a release callback that the caller
// must invoke when finished using the connection.
func (l *LiveDB) Acquire() (*sql.DB, func()) {
	if l == nil {
		return nil, noopRelease
	}
	if l.static {
		return l.staticConn, noopRelease
	}
	interval := l.checkInterval.Load()
	if slot := l.cur.Load(); slot != nil {
		if interval > 0 && time.Now().UnixNano()-slot.checkedAt.Load() < interval {
			if slot.tryAcquire() {
				return slot.conn, slot.release
			}
		}
	}
	l.refresh()
	for i := 0; i < 4; i++ {
		slot := l.cur.Load()
		if slot == nil {
			return nil, noopRelease
		}
		if slot.tryAcquire() {
			return slot.conn, slot.release
		}
	}
	return nil, noopRelease
}

// Close retires the active connection pool. Any in-flight Acquire callers
// finish cleanly before the underlying *sql.DB closes.
func (l *LiveDB) Close() error {
	if l == nil || l.static {
		return nil
	}
	l.swapMu.Lock()
	if l.closed {
		l.swapMu.Unlock()
		return nil
	}
	l.closed = true
	old := l.cur.Swap(nil)
	l.swapMu.Unlock()
	if old != nil {
		old.retire()
	}
	return nil
}

func (l *LiveDB) refresh() {
	l.swapMu.Lock()
	defer l.swapMu.Unlock()
	if l.closed {
		return
	}
	slot := l.cur.Load()
	if slot == nil {
		return
	}
	now := time.Now().UnixNano()
	interval := l.checkInterval.Load()
	if interval > 0 && now-slot.checkedAt.Load() < interval {
		return
	}
	curInfo, err := os.Stat(l.path)
	if err != nil || curInfo.IsDir() {
		slot.checkedAt.Store(now)
		return
	}
	if sameFileSnapshot(slot.info, curInfo) {
		slot.checkedAt.Store(now)
		return
	}
	newConn, err := openPinnedReadOnly(l.path)
	if err != nil {
		slot.checkedAt.Store(now)
		return
	}
	next := &dbSlot{
		conn:     newConn,
		info:     curInfo,
		onRetire: l.onRetire,
	}
	next.checkedAt.Store(now)
	l.cur.Store(next)
	slot.retire()
}

func sameFileSnapshot(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	return os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

// openPinnedReadOnly opens a read-only pool and eagerly opens + verifies all
// pooled connections so every fd is pinned to the same verified SQLite inode.
// Disabling idle expiry prevents database/sql from lazily opening a different
// (potentially corrupt or newer) file by path while this slot is active.
func openPinnedReadOnly(path string) (*sql.DB, error) {
	conn, err := OpenReadOnly(path)
	if err != nil {
		return nil, err
	}
	conn.SetConnMaxIdleTime(0)
	conn.SetConnMaxLifetime(0)

	n := readPoolSize()
	ctx := context.Background()
	pinned := make([]*sql.Conn, 0, n)
	for i := 0; i < n; i++ {
		c, err := conn.Conn(ctx)
		if err != nil {
			for _, pc := range pinned {
				_ = pc.Close()
			}
			_ = conn.Close()
			return nil, err
		}
		var ok int
		if err := c.QueryRowContext(ctx, `SELECT 1 FROM sqlite_master LIMIT 1`).Scan(&ok); err != nil {
			_ = c.Close()
			for _, pc := range pinned {
				_ = pc.Close()
			}
			_ = conn.Close()
			return nil, err
		}
		pinned = append(pinned, c)
	}
	for _, pc := range pinned {
		_ = pc.Close()
	}
	return conn, nil
}
