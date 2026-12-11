package httpapi

import (
	"container/list"
	"sync"
	"time"
)

// SessionFocus is the last resolved entity set for one chat session.
type SessionFocus struct {
	Entities []string
	Intent   string
	Slots    map[string]any
	Question string
	LastSeen time.Time
}

type sessionEntry struct {
	id    string
	focus SessionFocus
}

// SessionFocusMap is a concurrency-safe LRU with TTL. It keeps different QQ
// group members / KOOK users from leaking referents into each other's turns.
type SessionFocusMap struct {
	mu      sync.Mutex
	max     int
	ttl     time.Duration
	now     func() time.Time
	order   *list.List
	entries map[string]*list.Element
}

// NewSessionFocusMap builds a map capped at max sessions with ttl expiry.
func NewSessionFocusMap(max int, ttl time.Duration) *SessionFocusMap {
	if max <= 0 {
		max = 512
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &SessionFocusMap{
		max: max, ttl: ttl, now: time.Now,
		order: list.New(), entries: map[string]*list.Element{},
	}
}

// Get returns a copy of the focus for id, refreshing its LRU position.
func (m *SessionFocusMap) Get(id string) (SessionFocus, bool) {
	if id == "" {
		return SessionFocus{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.entries[id]
	if !ok {
		return SessionFocus{}, false
	}
	entry := el.Value.(*sessionEntry)
	if m.expired(entry.focus) {
		m.removeElement(el)
		return SessionFocus{}, false
	}
	m.order.MoveToFront(el)
	return cloneFocus(entry.focus), true
}

// Put stores or refreshes one session focus and evicts the LRU/TTL tails.
func (m *SessionFocusMap) Put(id string, focus SessionFocus) {
	if id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evictExpired()
	if el, ok := m.entries[id]; ok {
		focus.LastSeen = m.now()
		el.Value.(*sessionEntry).focus = cloneFocus(focus)
		m.order.MoveToFront(el)
		return
	}
	focus.LastSeen = m.now()
	el := m.order.PushFront(&sessionEntry{id: id, focus: cloneFocus(focus)})
	m.entries[id] = el
	for len(m.entries) > m.max {
		if tail := m.order.Back(); tail != nil {
			m.removeElement(tail)
		}
	}
}

// Len returns the live session count after dropping expired entries.
func (m *SessionFocusMap) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.evictExpired()
	return len(m.entries)
}

func (m *SessionFocusMap) expired(focus SessionFocus) bool {
	return m.now().Sub(focus.LastSeen) > m.ttl
}

func (m *SessionFocusMap) evictExpired() {
	for el := m.order.Back(); el != nil; {
		prev := el.Prev()
		if m.expired(el.Value.(*sessionEntry).focus) {
			m.removeElement(el)
		}
		el = prev
	}
}

func (m *SessionFocusMap) removeElement(el *list.Element) {
	entry := el.Value.(*sessionEntry)
	delete(m.entries, entry.id)
	m.order.Remove(el)
}

func cloneFocus(in SessionFocus) SessionFocus {
	out := in
	out.Entities = append([]string(nil), in.Entities...)
	out.Slots = map[string]any{}
	for k, v := range in.Slots {
		out.Slots[k] = v
	}
	return out
}
