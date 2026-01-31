package keystore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"
)

type Store struct {
	mu    sync.RWMutex
	path  string
	ver   int
	salt  []byte
	keys  []KeyRecord
	index map[string]int // hash(hex) -> keys index
	mtime time.Time
	dirty bool
}

type FileFormat struct {
	Version int         `json:"version"`
	SaltB64 string      `json:"salt"`
	Keys    []KeyRecord `json:"keys"`
}

type KeyRecord struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	HashHex   string    `json:"hash"`
	CreatedAt time.Time `json:"created_at"`
	Revoked   bool      `json:"revoked"`
	Balance   int64     `json:"balance,omitempty"`
	Unlimited bool      `json:"unlimited,omitempty"`
}

func InitFile(path string) (*Store, error) {
	salt := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	ff := FileFormat{
		Version: 2,
		SaltB64: base64.StdEncoding.EncodeToString(salt),
		Keys:    nil,
	}
	b, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return nil, err
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	return NewFromFile(path)
}

func NewFromFile(path string) (*Store, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ff FileFormat
	if err := json.Unmarshal(b, &ff); err != nil {
		return nil, err
	}
	if ff.Version != 1 && ff.Version != 2 {
		return nil, fmt.Errorf("unsupported keys file version: %d", ff.Version)
	}
	salt, err := base64.StdEncoding.DecodeString(ff.SaltB64)
	if err != nil {
		return nil, fmt.Errorf("invalid salt: %w", err)
	}
	st := &Store{
		path: path,
		ver:  max(2, ff.Version),
		salt: salt,
		keys: ff.Keys,
	}
	if err := st.reindexLocked(); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil {
		st.mtime = fi.ModTime()
	}
	return st, nil
}

func (s *Store) Save(path string) error {
	s.mu.RLock()
	ff := FileFormat{
		Version: max(2, s.ver),
		SaltB64: base64.StdEncoding.EncodeToString(s.salt),
		Keys:    append([]KeyRecord(nil), s.keys...),
	}
	s.mu.RUnlock()

	b, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil {
		s.mu.Lock()
		s.mtime = fi.ModTime()
		s.dirty = false
		s.mu.Unlock()
	}
	return nil
}

func (s *Store) List() []KeyRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]KeyRecord, 0, len(s.keys))
	out = append(out, s.keys...)
	return out
}

func (s *Store) CreateKey(name string, now time.Time, balance int64, unlimited bool) (plain string, rec KeyRecord, err error) {
	plain, err = generateKey()
	if err != nil {
		return "", KeyRecord{}, err
	}
	id, err := generateID()
	if err != nil {
		return "", KeyRecord{}, err
	}
	hashHex := s.hashHex(plain)
	rec = KeyRecord{
		ID:        id,
		Name:      name,
		HashHex:   hashHex,
		CreatedAt: now.UTC(),
		Revoked:   false,
		Balance:   balance,
		Unlimited: unlimited,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, rec)
	if s.index == nil {
		s.index = map[string]int{}
	}
	s.index[hashHex] = len(s.keys) - 1
	s.dirty = true
	return plain, rec, nil
}

func (s *Store) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.keys {
		if s.keys[i].ID == id {
			s.keys[i].Revoked = true
			s.dirty = true
			return s.reindexLocked()
		}
	}
	return fmt.Errorf("id not found: %s", id)
}

func (s *Store) Verify(plain string) bool {
	hashHex := s.hashHex(plain)
	s.mu.RLock()
	idx, ok := s.index[hashHex]
	var rec *KeyRecord
	if ok && idx >= 0 && idx < len(s.keys) {
		rec = &s.keys[idx]
	}
	s.mu.RUnlock()
	return rec != nil && !rec.Revoked
}

func (s *Store) Lookup(plain string) (KeyRecord, bool) {
	hashHex := s.hashHex(plain)
	s.mu.RLock()
	idx, ok := s.index[hashHex]
	if !ok || idx < 0 || idx >= len(s.keys) {
		s.mu.RUnlock()
		return KeyRecord{}, false
	}
	rec := s.keys[idx]
	s.mu.RUnlock()
	if rec.Revoked {
		return KeyRecord{}, false
	}
	return rec, true
}

func (s *Store) Debit(plain string, cost int64) (newBalance int64, ok bool) {
	if cost <= 0 {
		rec, ok := s.Lookup(plain)
		if !ok {
			return 0, false
		}
		return rec.Balance, true
	}
	hashHex := s.hashHex(plain)
	s.mu.Lock()
	defer s.mu.Unlock()
	idx, ok := s.index[hashHex]
	if !ok || idx < 0 || idx >= len(s.keys) {
		return 0, false
	}
	rec := &s.keys[idx]
	if rec.Revoked {
		return 0, false
	}
	if rec.Unlimited {
		return rec.Balance, true
	}
	rec.Balance -= cost
	s.dirty = true
	return rec.Balance, true
}

func (s *Store) SetBalance(id string, balance int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.keys {
		if s.keys[i].ID == id {
			s.keys[i].Balance = balance
			s.dirty = true
			return s.reindexLocked()
		}
	}
	return fmt.Errorf("id not found: %s", id)
}

func (s *Store) TopUp(id string, amount int64) error {
	if amount < 0 {
		return errors.New("amount must be >= 0")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.keys {
		if s.keys[i].ID == id {
			s.keys[i].Balance += amount
			s.dirty = true
			return s.reindexLocked()
		}
	}
	return fmt.Errorf("id not found: %s", id)
}

func (s *Store) StartAutoReload(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := s.reloadIfChanged(logger); err != nil && logger != nil {
					logger.Warn("keys reload failed", "err", err)
				}
			}
		}
	}()
}

func (s *Store) StartAutoSave(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		return
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.mu.RLock()
				dirty := s.dirty
				path := s.path
				s.mu.RUnlock()
				if !dirty {
					continue
				}
				if err := s.Save(path); err != nil && logger != nil {
					logger.Warn("keys autosave failed", "err", err)
				}
			}
		}
	}()
}

func (s *Store) reloadIfChanged(logger *slog.Logger) error {
	fi, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	s.mu.RLock()
	last := s.mtime
	s.mu.RUnlock()
	if !fi.ModTime().After(last) {
		return nil
	}

	st, err := NewFromFile(s.path)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.ver = st.ver
	s.salt = st.salt
	s.keys = st.keys
	s.index = st.index
	s.mtime = fi.ModTime()
	s.dirty = false
	s.mu.Unlock()
	if logger != nil {
		logger.Info("reloaded keys file", "path", s.path)
	}
	return nil
}

func (s *Store) reindexLocked() error {
	index := make(map[string]int, len(s.keys))
	for i := range s.keys {
		h := s.keys[i].HashHex
		if h == "" {
			return errors.New("key record missing hash")
		}
		index[h] = i
	}
	s.index = index
	return nil
}

func (s *Store) hashHex(plain string) string {
	h := sha256.Sum256(append(append([]byte(nil), s.salt...), []byte(plain)...))
	return hex.EncodeToString(h[:])
}

func generateKey() (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return "aas_sk_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func generateID() (string, error) {
	b := make([]byte, 9)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return "k_" + base64.RawURLEncoding.EncodeToString(b), nil
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
