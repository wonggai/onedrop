package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"onedrop/internal/drop"
)

// SessionRecord stores the active reusable external CLI session for one drop (or workflow role).
type SessionRecord struct {
	SessionID string    `json:"session_id"`
	Engine    string    `json:"engine"`
	Turns     int       `json:"turns"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionStore persists per-drop / per-role external CLI session IDs for `session: continue`.
type SessionStore struct {
	mu      sync.Mutex
	path    string
	records map[string]SessionRecord
}

// NewSessionStore creates and loads a persistent SessionStore at path (empty path -> in-memory only).
func NewSessionStore(path string) *SessionStore {
	s := &SessionStore{
		path:    strings.TrimSpace(path),
		records: make(map[string]SessionRecord),
	}
	s.load()
	return s
}

func (s *SessionStore) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var saved map[string]SessionRecord
	if json.Unmarshal(data, &saved) == nil && saved != nil {
		s.records = saved
	}
}

func (s *SessionStore) saveLocked() {
	if s.path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	data, err := json.MarshalIndent(s.records, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(s.path, data, 0o644)
}

// Lookup returns a valid reusable session ID and the upcoming 1-based turn number,
// or ("", 1) when no active session exists or the reset policy expired the previous session.
func (s *SessionStore) Lookup(key, engine, resetSpec string, now time.Time) (resumeID string, nextTurn int) {
	if s == nil || strings.TrimSpace(key) == "" {
		return "", 1
	}
	if now.IsZero() {
		now = time.Now()
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.records[key]
	if !ok || strings.TrimSpace(rec.SessionID) == "" || rec.Engine != engine {
		return "", 1
	}
	if isSessionExpired(rec, resetSpec, now) {
		delete(s.records, key)
		s.saveLocked()
		return "", 1
	}
	return rec.SessionID, rec.Turns + 1
}

// Record stores or updates the active session ID and turn count for key.
func (s *SessionStore) Record(key, engine, sessionID string, turns int, now time.Time) {
	if s == nil || strings.TrimSpace(key) == "" || strings.TrimSpace(sessionID) == "" {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	if turns <= 0 {
		turns = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, existed := s.records[key]
	created := now
	if existed && prev.SessionID == sessionID && !prev.CreatedAt.IsZero() {
		created = prev.CreatedAt
	}
	s.records[key] = SessionRecord{
		SessionID: sessionID,
		Engine:    engine,
		Turns:     turns,
		CreatedAt: created,
		UpdatedAt: now,
	}
	s.saveLocked()
}

// Reset removes the saved session for dropID and any of its workflow sub-roles (`dropID:*`).
func (s *SessionStore) Reset(dropID string) {
	if s == nil || strings.TrimSpace(dropID) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prefix := dropID + ":"
	changed := false
	for k := range s.records {
		if k == dropID || strings.HasPrefix(k, prefix) {
			delete(s.records, k)
			changed = true
		}
	}
	if changed {
		s.saveLocked()
	}
}

func isSessionExpired(rec SessionRecord, resetSpec string, now time.Time) bool {
	spec := strings.ToLower(strings.TrimSpace(resetSpec))
	switch spec {
	case "", "never":
		return false
	case "daily":
		y1, m1, d1 := rec.UpdatedAt.In(now.Location()).Date()
		y2, m2, d2 := now.Date()
		return y1 != y2 || m1 != m2 || d1 != d2
	case "weekly":
		y1, w1 := rec.UpdatedAt.In(now.Location()).ISOWeek()
		y2, w2 := now.ISOWeek()
		return y1 != y2 || w1 != w2
	default:
		n, err := strconv.Atoi(spec)
		if err != nil || n <= 0 {
			return false
		}
		return rec.Turns >= n
	}
}

// ResolveSessionMode resolves the effective SessionMode for a drop (session: > keep_session: > global KeepSession).
func ResolveSessionMode(d *drop.Drop, opts RunOptions) drop.SessionMode {
	if d != nil {
		if d.Session != "" {
			return d.Session
		}
		if d.KeepSession != nil {
			if *d.KeepSession {
				return drop.SessionKeep
			}
			return drop.SessionEphemeral
		}
	}
	if opts.KeepSession {
		return drop.SessionKeep
	}
	return drop.SessionEphemeral
}
