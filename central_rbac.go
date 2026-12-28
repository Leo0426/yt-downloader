package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const centralRecheck = time.Minute

type centralLease struct {
	mu           sync.Mutex
	check        sync.Mutex
	subject      string
	roles        []string
	refreshToken string
	validUntil   time.Time
	checkedAt    time.Time
}

type centralGrant struct {
	roles      []string
	validUntil time.Time
	checkedAt  time.Time
}

func (g centralGrant) fresh(now time.Time) bool {
	return len(g.roles) > 0 && now.Before(g.validUntil) && now.Before(g.checkedAt.Add(centralRecheck))
}

func (l *centralLease) snapshot() centralGrant {
	l.mu.Lock()
	defer l.mu.Unlock()
	return centralGrant{l.roles, l.validUntil, l.checkedAt}
}

func (l *centralLease) refresh(r *http.Request, s *personalLogin) {
	if l.snapshot().fresh(time.Now()) {
		return
	}
	l.check.Lock()
	defer l.check.Unlock()
	started := time.Now()
	if l.refreshToken == "" || l.snapshot().fresh(started) {
		return
	}
	ctx := oidc.ClientContext(r.Context(), s.http)
	tokens, err := s.client.TokenSource(ctx, &oauth2.Token{RefreshToken: l.refreshToken}).Token()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roles, l.refreshToken = nil, ""
	if err != nil {
		return
	}
	subject, roles, expires, err := s.centralClaims(ctx, tokens, "")
	if err == nil && subject == l.subject {
		l.roles, l.refreshToken, l.validUntil, l.checkedAt = roles, tokens.RefreshToken, expires, started
	}
}

func (s *identityStore) managedPath() string {
	return filepath.Join(filepath.Dir(s.path), "central-accounts.json")
}

func (s *identityStore) readManaged() error {
	raw, err := os.ReadFile(s.managedPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &s.managed) != nil || s.managed == nil {
		return errors.New("centrally managed account registry is invalid")
	}
	for id, managed := range s.managed {
		if id == "" || !managed {
			return errors.New("centrally managed account registry is invalid")
		}
	}
	return nil
}

func (s *identityStore) configureCentral(personal *personalLogin) error {
	s.personal = personal
	_, err := s.loadBindings()
	return err
}

func (s *identityStore) loadBindings() (map[string]string, error) {
	if s.personal == nil {
		return nil, nil
	}
	bindings, err := s.personal.bindings()
	if err != nil {
		return nil, err
	}
	var adopted map[string]bool
	for _, id := range bindings {
		if s.managed[id] {
			continue
		}
		if adopted == nil {
			adopted = maps.Clone(s.managed)
		}
		adopted[id] = true
	}
	if adopted == nil {
		return bindings, nil
	}
	raw, err := json.Marshal(adopted)
	if err != nil {
		return nil, err
	}
	if err := atomicWrite(s.managedPath(), raw); err != nil {
		return nil, err
	}
	s.managed = adopted
	return bindings, nil
}

func (s *identityStore) issueOIDC(w http.ResponseWriter, r *http.Request, lease *centralLease) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	bindings, err := s.loadBindings()
	if err != nil {
		return false
	}
	id := bindings[lease.subject]
	user, ok := s.data.Users[id]
	if !ok || user.Disabled || !lease.snapshot().fresh(time.Now()) {
		return false
	}
	s.issue(w, r, id, true, lease)
	return true
}

func (s *identityStore) refreshSession(r *http.Request) {
	if s.personal == nil {
		return
	}
	cookie, err := r.Cookie(accountCookieName(r))
	if err != nil || cookie.Value == "" || len(cookie.Value) > 128 {
		return
	}
	s.mu.Lock()
	session := s.sessions[sha256.Sum256([]byte(cookie.Value))]
	s.mu.Unlock()
	if session.central != nil && strings.EqualFold(session.host, r.Host) && time.Now().Before(session.expires) {
		session.central.refresh(r, s.personal)
	}
}
