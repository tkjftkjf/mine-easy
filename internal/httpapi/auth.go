package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
)

const (
	sessionCookie = "__Host-mine-easy"
	sessionTTL    = 12 * time.Hour
	maxSessions   = 256
)

type auth struct {
	passwordHash []byte
	attempts     *rate.Limiter
	checking     chan struct{}
	mu           sync.Mutex
	sessions     map[string]time.Time
}

func newAuth(hash string) *auth {
	return &auth{
		passwordHash: []byte(hash),
		// The whole deployment shares a password. Bound guesses across clients
		// without depending on proxy-supplied addresses.
		attempts: rate.NewLimiter(rate.Every(12*time.Second), 5),
		checking: make(chan struct{}, 1),
		sessions: make(map[string]time.Time),
	}
}

func (a *auth) authenticated(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().Before(a.sessions[cookie.Value]) {
		return true
	}
	delete(a.sessions, cookie.Value)
	return false
}

func (a *auth) login(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}

	select {
	case a.checking <- struct{}{}:
		defer func() { <-a.checking }()
	default:
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "another login is in progress")
		return
	}
	if !a.attempts.Allow() {
		w.Header().Set("Retry-After", "12")
		writeError(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	if len(request.Password) == 0 || len(request.Password) > 72 ||
		bcrypt.CompareHashAndPassword(a.passwordHash, []byte(request.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}

	var random [32]byte
	_, _ = rand.Read(random[:]) // crypto/rand terminates the process if its source fails.
	token := base64.RawURLEncoding.EncodeToString(random[:])
	now := time.Now()
	expires := now.Add(sessionTTL)
	a.mu.Lock()
	a.removeSession(r)
	var oldest string
	for id, expiry := range a.sessions {
		if !now.Before(expiry) {
			delete(a.sessions, id)
		} else if oldest == "" || expiry.Before(a.sessions[oldest]) {
			oldest = id
		}
	}
	if len(a.sessions) >= maxSessions {
		delete(a.sessions, oldest)
	}
	a.sessions[token] = expires
	a.mu.Unlock()

	setSessionCookie(w, token, expires, int(sessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": true})
}

func (a *auth) logout(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.removeSession(r)
	a.mu.Unlock()
	setSessionCookie(w, "", time.Unix(0, 0), -1)
	writeJSON(w, http.StatusOK, map[string]bool{"authenticated": false})
}

func (a *auth) removeSession(r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		delete(a.sessions, cookie.Value)
	}
}

func setSessionCookie(w http.ResponseWriter, value string, expires time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", Expires: expires, MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}
