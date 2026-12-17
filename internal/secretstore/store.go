package secretstore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const RelDir, RefPrefix, DefaultTTL, MaxTTL, MinTTL, sweepEvery = "state/secrets", "pbl_sec_", 30 * time.Minute, 24 * time.Hour, 1 * time.Minute, 5 * time.Minute

var ErrRefNotFound, ErrRefMismatch, ErrStoreClosed = errors.New("secret ref not found or expired"), errors.New("secret ref does not belong to this bot"), errors.New("secret store is closed")

type trackedFile struct {
	path      string
	expiresAt time.Time
}
type trackedRef struct {
	secretID, botID, value string
	expiresAt              time.Time
}
type Store struct {
	dir          string
	mu           sync.Mutex
	closed       bool
	byID         map[string][]trackedFile
	refs         map[string]trackedRef
	refsBySecret map[string][]string
	stopCh       chan struct{}
	closeWG      sync.WaitGroup
}

func New(dir string) (*Store, error) {
	if dir = strings.TrimSpace(dir); dir == "" {
		return nil, errors.New("secret store dir is required")
	}
	if err := ensurePrivateDir(dir); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, byID: make(map[string][]trackedFile), refs: make(map[string]trackedRef), refsBySecret: make(map[string][]string), stopCh: make(chan struct{})}
	s.sweepOrphansOnStart()
	s.closeWG.Add(1)
	go s.sweepLoop()
	return s, nil
}
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}
func NormalizeTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultTTL
	}
	if ttl < MinTTL {
		return MinTTL
	}
	return zzPick(ttl > MaxTTL, MaxTTL, ttl)
}
func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create secret dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("chmod secret dir: %w", err)
	}
	return nil
}
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
func writePrivateAtomic(dir, value string) (string, error) {
	name := "s_" + randomHex(16)
	finalPath := filepath.Join(dir, name)
	partialPath := finalPath + ".partial"
	f, err := os.OpenFile(partialPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("create secret file: %w", err)
		}
		if dErr := ensurePrivateDir(dir); dErr != nil {
			return "", dErr
		}
		f, err = os.OpenFile(partialPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return "", fmt.Errorf("create secret file: %w", err)
		}
	}
	_, wErr := f.WriteString(value)
	var chErr error
	if wErr == nil {
		chErr = f.Chmod(0o600)
	}
	cErr := f.Close()
	if wErr != nil {
		wipeAndRemove(partialPath)
		return "", fmt.Errorf("write secret file: %w", wErr)
	}
	if chErr != nil {
		wipeAndRemove(partialPath)
		return "", fmt.Errorf("chmod secret file: %w", chErr)
	}
	if cErr != nil {
		wipeAndRemove(partialPath)
		return "", fmt.Errorf("close secret file: %w", cErr)
	}
	if err := os.Rename(partialPath, finalPath); err != nil {
		wipeAndRemove(partialPath)
		return "", fmt.Errorf("commit secret file: %w", err)
	}
	return finalPath, nil
}
func wipeAndRemove(path string) {
	if path == "" {
		return
	}
	if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			zeros, rem := make([]byte, min(st.Size(), 64*1024)), st.Size()
			for rem > 0 {
				chunk := zeros
				zzIf(int64(len(chunk)) > rem, func() { chunk = zeros[:rem] })
				n, wErr := f.Write(chunk)
				if wErr != nil || n <= 0 {
					break
				}
				rem -= int64(n)
			}
			_ = f.Close()
		}
	}
	_ = os.Remove(path)
}
func (s *Store) WriteFile(secretID, value string, ttl time.Duration) (string, time.Time, error) {
	if s == nil {
		return "", time.Time{}, ErrStoreClosed
	}
	secretID = strings.TrimSpace(secretID)
	zzIf(secretID == "", func() { secretID = "sec_" + randomHex(8) })
	ttl = NormalizeTTL(ttl)
	expiresAt := time.Now().UTC().Add(ttl)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", time.Time{}, ErrStoreClosed
	}
	s.mu.Unlock()
	path, err := writePrivateAtomic(s.dir, value)
	if err != nil {
		return "", time.Time{}, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		wipeAndRemove(path)
		return "", time.Time{}, ErrStoreClosed
	}
	s.byID[secretID] = append(s.byID[secretID], trackedFile{path: path, expiresAt: expiresAt})
	s.mu.Unlock()
	return path, expiresAt, nil
}
func (s *Store) WriteFiles(secretID string, values map[string]string, ttl time.Duration) (map[string]string, time.Time, error) {
	if s == nil {
		return nil, time.Time{}, ErrStoreClosed
	}
	secretID = strings.TrimSpace(secretID)
	zzIf(secretID == "", func() { secretID = "sec_" + randomHex(8) })
	ttl = NormalizeTTL(ttl)
	expiresAt := time.Now().UTC().Add(ttl)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, time.Time{}, ErrStoreClosed
	}
	s.mu.Unlock()
	out, created := make(map[string]string, len(values)), make([]trackedFile, 0, len(values))
	for k, v := range values {
		p, err := writePrivateAtomic(s.dir, v)
		if err != nil {
			for _, tf := range created {
				wipeAndRemove(tf.path)
			}
			return nil, time.Time{}, err
		}
		out[k], created = p, append(created, trackedFile{path: p, expiresAt: expiresAt})
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		for _, tf := range created {
			wipeAndRemove(tf.path)
		}
		return nil, time.Time{}, ErrStoreClosed
	}
	s.byID[secretID] = append(s.byID[secretID], created...)
	s.mu.Unlock()
	return out, expiresAt, nil
}
func (s *Store) SaveRef(secretID, botID, value string, ttl time.Duration) (string, time.Time, error) {
	if s == nil {
		return "", time.Time{}, ErrStoreClosed
	}
	ttl = NormalizeTTL(ttl)
	expiresAt, ref := time.Now().UTC().Add(ttl), RefPrefix+randomHex(20)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", time.Time{}, ErrStoreClosed
	}
	sid := strings.TrimSpace(secretID)
	s.refs[ref] = trackedRef{secretID: sid, botID: strings.TrimSpace(botID), value: value, expiresAt: expiresAt}
	if sid != "" {
		s.refsBySecret[sid] = append(s.refsBySecret[sid], ref)
	}
	return ref, expiresAt, nil
}
func (s *Store) ConsumeRef(ref, botID string) (string, error) {
	if s == nil {
		return "", ErrStoreClosed
	}
	ref, botID = strings.TrimSpace(ref), strings.TrimSpace(botID)
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.refs[ref]
	if !ok {
		return "", ErrRefNotFound
	}
	if time.Now().UTC().After(entry.expiresAt) {
		delete(s.refs, ref)
		return "", ErrRefNotFound
	}
	if entry.botID != "" && botID != "" && entry.botID != botID {
		return "", ErrRefMismatch
	}
	delete(s.refs, ref)
	return entry.value, nil
}
func (s *Store) Revoke(secretID string) int {
	if s == nil {
		return 0
	}
	if secretID = strings.TrimSpace(secretID); secretID == "" {
		return 0
	}
	s.mu.Lock()
	files := s.byID[secretID]
	delete(s.byID, secretID)
	removed := len(files)
	if refs := s.refsBySecret[secretID]; len(refs) > 0 {
		delete(s.refsBySecret, secretID)
		for _, ref := range refs {
			if _, ok := s.refs[ref]; ok {
				delete(s.refs, ref)
				removed++
			}
		}
	}
	s.mu.Unlock()
	for _, tf := range files {
		wipeAndRemove(tf.path)
	}
	return removed
}
func (s *Store) SweepExpired() int {
	if s == nil {
		return 0
	}
	now := time.Now().UTC()
	var toDelete []string
	removed := 0
	s.mu.Lock()
	for id, files := range s.byID {
		kept := files[:0]
		for _, tf := range files {
			if now.After(tf.expiresAt) {
				toDelete = append(toDelete, tf.path)
			} else {
				kept = append(kept, tf)
			}
		}
		if len(kept) == 0 {
			delete(s.byID, id)
		} else {
			s.byID[id] = kept
		}
	}
	for ref, entry := range s.refs {
		if now.After(entry.expiresAt) {
			delete(s.refs, ref)
			removed++
		}
	}
	s.mu.Unlock()
	for _, p := range toDelete {
		wipeAndRemove(p)
		removed++
	}
	return removed
}
func (s *Store) sweepOrphansOnStart() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		zzIf(strings.HasPrefix(name, "s_"), func() { wipeAndRemove(filepath.Join(s.dir, name)) })
	}
}
func (s *Store) sweepLoop() {
	defer s.closeWG.Done()
	ticker := time.NewTicker(sweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.SweepExpired()
		}
	}
}
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var toDelete []string
	for _, files := range s.byID {
		for _, tf := range files {
			toDelete = append(toDelete, tf.path)
		}
	}
	s.byID, s.refs = make(map[string][]trackedFile), make(map[string]trackedRef)
	close(s.stopCh)
	s.mu.Unlock()
	s.closeWG.Wait()
	for _, p := range toDelete {
		wipeAndRemove(p)
	}
}
