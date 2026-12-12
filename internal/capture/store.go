package capture

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

type Store struct {
	mu      sync.RWMutex
	entries []*Entry
	byID    map[int64]*Entry
	next    int64
	max     int
	subs    map[chan []byte]struct{}
}

func NewStore(max int) *Store {
	return &Store{byID: map[int64]*Entry{}, max: max, subs: map[chan []byte]struct{}{}}
}

func (s *Store) Add(e *Entry) {
	s.mu.Lock()
	s.next++
	e.ID = s.next
	s.entries = append(s.entries, e)
	s.byID[e.ID] = e
	var evicted []int64
	for len(s.entries) > s.max {
		old := s.entries[0]
		s.entries = s.entries[1:]
		delete(s.byID, old.ID)
		evicted = append(evicted, old.ID)
	}
	sum := e.summary()
	s.mu.Unlock()
	for _, id := range evicted {
		s.Broadcast(map[string]any{"t": "evict", "id": id})
	}
	s.Broadcast(map[string]any{"t": "add", "e": sum})
}

func (s *Store) Update(e *Entry, fn func()) {
	s.mu.Lock()
	fn()
	sum := e.summary()
	s.mu.Unlock()
	s.Broadcast(map[string]any{"t": "update", "e": sum})
}

func (s *Store) Clear() {
	s.mu.Lock()
	s.entries = nil
	s.byID = map[int64]*Entry{}
	s.mu.Unlock()
	s.Broadcast(map[string]any{"t": "clear"})
}

func (s *Store) Summaries() []Summary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Summary, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.summary())
	}
	return out
}

// Get returns a copy so nothing is read while the proxy writes.
func (s *Store) Get(id int64) (Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.byID[id]
	if !ok {
		return Entry{}, false
	}
	return *e, true
}

func (s *Store) All(ids map[int64]bool) []Entry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Entry
	for _, e := range s.entries {
		if ids == nil || ids[e.ID] {
			out = append(out, *e)
		}
	}
	return out
}

func (s *Store) Search(q string) []int64 {
	q = strings.ToLower(q)
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := []int64{}
	has := func(x string) bool { return strings.Contains(strings.ToLower(x), q) }
	hdr := func(h http.Header) bool {
		for k, vv := range h {
			for _, v := range vv {
				if has(k + ": " + v) {
					return true
				}
			}
		}
		return false
	}
	for _, e := range s.entries {
		match := has(e.URL) || has(e.MappedURL) || has(e.ReqBody) || has(e.RespBody) || hdr(e.ReqHeaders) || hdr(e.RespHeaders)
		for _, op := range e.GQL {
			match = match || has(op.Name)
		}
		if match {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func (s *Store) Subscribe() chan []byte {
	ch := make(chan []byte, 512)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch
}

func (s *Store) Unsubscribe(ch chan []byte) {
	s.mu.Lock()
	delete(s.subs, ch)
	s.mu.Unlock()
}

// Broadcast sends msg to every subscriber (slow clients lose it).
func (s *Store) Broadcast(msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch := range s.subs {
		select {
		case ch <- b:
		default: // slow client: the message is dropped; on reconnect it gets the full state
		}
	}
}
