package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"recording-manager/internal/models"
	"recording-manager/internal/store"
)

const cookieName = "recmgr_session"

type ctxKey struct{}

func withUser(ctx context.Context, u *models.User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// currentUser is set by the auth middleware on every non-public route.
func currentUser(r *http.Request) *models.User {
	u, _ := r.Context().Value(ctxKey{}).(*models.User)
	return u
}

func uid(r *http.Request) string {
	if u := currentUser(r); u != nil {
		return u.ID
	}
	return ""
}

// guard wraps a handler with a minimum role. "" means public.
func (a *API) guard(minRole string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeError(w, fmt.Errorf("%w: cross-site request refused", errForbidden))
			return
		}
		if minRole == "" {
			next(w, r)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || c.Value == "" {
			writeError(w, errUnauthenticated)
			return
		}
		u, renewed, err := a.store.SessionUser(r.Context(), c.Value)
		if err != nil {
			clearCookie(w, r)
			writeError(w, errUnauthenticated)
			return
		}
		if !renewed.IsZero() {
			setCookie(w, r, c.Value, renewed)
		}
		if models.RoleRank(u.Role) < models.RoleRank(minRole) {
			writeError(w, fmt.Errorf("%w: your role (%s) can't do this", errForbidden, u.Role))
			return
		}
		next(w, r.WithContext(withUser(r.Context(), u)))
	}
}

var (
	errUnauthenticated = errors.New("sign in to continue")
	errForbidden       = errors.New("forbidden")
)

// sameOrigin rejects state-changing requests sent from other sites. Browsers
// always send Origin on cross-site POST/PUT/PATCH/DELETE.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true // same-origin navigations and non-browser clients
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return strings.EqualFold(u.Host, host)
}

func secure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func setCookie(w http.ResponseWriter, r *http.Request, token string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", Expires: exp,
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode,
	})
}

func clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
}

// ---- login throttling ------------------------------------------------------------

type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

const (
	loginWindow   = 15 * time.Minute
	loginAttempts = 10
)

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	recent := l.hits[key][:0]
	for _, t := range l.hits[key] {
		if now.Sub(t) < loginWindow {
			recent = append(recent, t)
		}
	}
	l.hits[key] = recent
	return len(recent) < loginAttempts
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.hits[key] = append(l.hits[key], time.Now())
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.hits, key)
}

// clientIP uses the last X-Forwarded-For hop: the address our own proxy saw.
// Earlier entries come from the client and can be forged.
func clientIP(r *http.Request) string {
	if f := r.Header.Get("X-Forwarded-For"); f != "" {
		parts := strings.Split(f, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// ---- handlers ----------------------------------------------------------------------

func (a *API) authStatus(w http.ResponseWriter, r *http.Request) error {
	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		return err
	}
	out := map[string]any{"setup_required": n == 0, "user": nil}
	if c, err := r.Cookie(cookieName); err == nil && c.Value != "" {
		if u, _, err := a.store.SessionUser(r.Context(), c.Value); err == nil {
			out["user"] = u
		}
	}
	return writeJSON(w, out)
}

func (a *API) startSession(w http.ResponseWriter, r *http.Request, u models.User) error {
	token, exp, err := a.store.CreateSession(r.Context(), u.ID, r.UserAgent())
	if err != nil {
		return err
	}
	setCookie(w, r, token, exp)
	return writeJSON(w, map[string]any{"user": u})
}

// setup creates the first admin. It only works while there are no users.
func (a *API) setup(w http.ResponseWriter, r *http.Request) error {
	var in store.UserInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	a.setupMu.Lock()
	defer a.setupMu.Unlock()
	n, err := a.store.CountUsers(r.Context())
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: setup is already done; sign in instead", errForbidden)
	}
	role := models.RoleAdmin
	in.Role = &role
	u, err := a.store.CreateUser(r.Context(), in)
	if err != nil {
		return err
	}
	return a.startSession(w, r, u)
}

func (a *API) login(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	key := clientIP(r) + "|" + strings.ToLower(strings.TrimSpace(in.Email))
	if !a.logins.allow(key) {
		return fmt.Errorf("%w: too many attempts; try again in a few minutes", errTooMany)
	}
	u, err := a.store.Authenticate(r.Context(), in.Email, in.Password)
	if err != nil {
		a.logins.fail(key)
		return fmt.Errorf("%w: %v", errUnauthenticatedLogin, err)
	}
	a.logins.reset(key)
	return a.startSession(w, r, u)
}

var (
	errTooMany              = errors.New("rate limited")
	errUnauthenticatedLogin = errors.New("login failed")
)

func (a *API) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(cookieName); err == nil {
		a.store.DeleteSession(r.Context(), c.Value)
	}
	clearCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// updateMe lets anyone change their own name or password (with the current password).
func (a *API) updateMe(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name            *string `json:"name"`
		Password        *string `json:"password"`
		CurrentPassword string  `json:"current_password"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	me := currentUser(r)
	if in.Password != nil {
		if err := a.store.CheckPassword(r.Context(), me.ID, in.CurrentPassword); err != nil {
			return err
		}
	}
	u, err := a.store.UpdateUser(r.Context(), me.ID, store.UserInput{Name: in.Name, Password: in.Password})
	if err != nil {
		return err
	}
	if in.Password != nil {
		// Password changes end every session, including this one; start a fresh one.
		return a.startSession(w, r, u)
	}
	return writeJSON(w, map[string]any{"user": u})
}

func (a *API) listUsers(w http.ResponseWriter, r *http.Request) error {
	u, err := a.store.ListUsers(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, u)
}

func (a *API) createUser(w http.ResponseWriter, r *http.Request) error {
	var in store.UserInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, err := a.store.CreateUser(r.Context(), in)
	if err != nil {
		return err
	}
	return writeJSON(w, u)
}

func (a *API) updateUser(w http.ResponseWriter, r *http.Request) error {
	var in store.UserInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	u, err := a.store.UpdateUser(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	return writeJSON(w, u)
}

func (a *API) deleteUser(w http.ResponseWriter, r *http.Request) error {
	if r.PathValue("id") == uid(r) {
		return fmt.Errorf("%w: you can't delete your own account", store.ErrInvalid)
	}
	if err := a.store.DeleteUser(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
