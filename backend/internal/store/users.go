package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"recording-manager/internal/models"
)

const (
	SessionTTL       = 30 * 24 * time.Hour
	minPasswordLen   = 8
	sessionRefreshAt = 15 * 24 * time.Hour // extend sessions with less than this left
)

var ErrBadLogin = errors.New("wrong email or password")

// dummyHash keeps a failed lookup about as slow as a real password check.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)

func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func hashPassword(pw string) (string, error) {
	if len(pw) < minPasswordLen {
		return "", fmt.Errorf("%w: password must be at least %d characters", ErrInvalid, minPasswordLen)
	}
	if len(pw) > 72 {
		return "", fmt.Errorf("%w: password must be at most 72 characters", ErrInvalid)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

func (s *Store) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Model(&models.User{}).Count(&n).Error
	return n, err
}

type UserInput struct {
	Email    *string `json:"email"`
	Name     *string `json:"name"`
	Role     *string `json:"role"`
	Password *string `json:"password"`
	Disabled *bool   `json:"disabled"`
}

func (s *Store) CreateUser(ctx context.Context, in UserInput) (models.User, error) {
	u := models.User{ID: uuid.NewString(), Role: models.RoleEditor}
	if in.Email == nil || in.Password == nil {
		return u, fmt.Errorf("%w: email and password are required", ErrInvalid)
	}
	if err := applyUserInput(&u, in); err != nil {
		return u, err
	}
	err := s.db.WithContext(ctx).Create(&u).Error
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return u, fmt.Errorf("%w: someone already uses %s", ErrInvalid, u.Email)
	}
	return u, err
}

func applyUserInput(u *models.User, in UserInput) error {
	if in.Email != nil {
		e := normEmail(*in.Email)
		if _, err := mail.ParseAddress(e); err != nil || !strings.Contains(e, "@") {
			return fmt.Errorf("%w: enter a valid email address", ErrInvalid)
		}
		u.Email = e
	}
	if in.Name != nil {
		u.Name = strings.TrimSpace(*in.Name)
	}
	if u.Name == "" {
		u.Name = strings.Split(u.Email, "@")[0]
	}
	if in.Role != nil {
		if models.RoleRank(*in.Role) == 0 {
			return fmt.Errorf("%w: role must be admin, editor or viewer", ErrInvalid)
		}
		u.Role = *in.Role
	}
	if in.Password != nil {
		h, err := hashPassword(*in.Password)
		if err != nil {
			return err
		}
		u.PasswordHash = h
	}
	if in.Disabled != nil {
		u.Disabled = *in.Disabled
	}
	return nil
}

// SeedAdmin creates an admin from env vars when there are no users yet.
func (s *Store) SeedAdmin(ctx context.Context, email, password string) error {
	if email == "" || password == "" {
		return nil
	}
	n, err := s.CountUsers(ctx)
	if err != nil || n > 0 {
		return err
	}
	role := models.RoleAdmin
	_, err = s.CreateUser(ctx, UserInput{Email: &email, Password: &password, Role: &role})
	return err
}

func (s *Store) ListUsers(ctx context.Context) ([]models.User, error) {
	out := []models.User{}
	return out, s.db.WithContext(ctx).Order("lower(name)").Find(&out).Error
}

func (s *Store) GetUser(ctx context.Context, id string) (models.User, error) {
	var u models.User
	err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error
	return u, notFound(err, "user")
}

// UpdateUser edits a user. It refuses to leave the team without an active admin.
func (s *Store) UpdateUser(ctx context.Context, id string, in UserInput) (models.User, error) {
	var u models.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(forUpdate).First(&u, "id = ?", id).Error; err != nil {
			return notFound(err, "user")
		}
		wasAdmin := u.Role == models.RoleAdmin && !u.Disabled
		if err := applyUserInput(&u, in); err != nil {
			return err
		}
		if wasAdmin && (u.Role != models.RoleAdmin || u.Disabled) {
			if err := lastAdminGuard(tx, u.ID); err != nil {
				return err
			}
		}
		if err := tx.Save(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				return fmt.Errorf("%w: someone already uses %s", ErrInvalid, u.Email)
			}
			return err
		}
		// Changing the password or disabling the account signs the user out everywhere.
		if in.Password != nil || u.Disabled {
			return tx.Where("user_id = ?", u.ID).Delete(&models.Session{}).Error
		}
		return nil
	})
	return u, err
}

func lastAdminGuard(tx *gorm.DB, exceptID string) error {
	var n int64
	if err := tx.Model(&models.User{}).Where("role = ? AND NOT disabled AND id <> ?", models.RoleAdmin, exceptID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: there must be at least one active admin", ErrInvalid)
	}
	return nil
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u models.User
		if err := tx.First(&u, "id = ?", id).Error; err != nil {
			return notFound(err, "user")
		}
		if u.Role == models.RoleAdmin && !u.Disabled {
			if err := lastAdminGuard(tx, u.ID); err != nil {
				return err
			}
		}
		// Attribution columns hold plain ids; they simply stop resolving to a name.
		return tx.Delete(&u).Error
	})
}

// Authenticate checks an email and password. Timing is similar for unknown emails.
func (s *Store) Authenticate(ctx context.Context, email, password string) (models.User, error) {
	var u models.User
	err := s.db.WithContext(ctx).First(&u, "email = ?", normEmail(email)).Error
	if err != nil {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return u, ErrBadLogin
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil || u.Disabled {
		return u, ErrBadLogin
	}
	now := time.Now()
	s.db.WithContext(ctx).Model(&u).Update("last_login_at", now)
	u.LastLoginAt = &now
	return u, nil
}

// CheckPassword verifies a user's current password (for password changes).
func (s *Store) CheckPassword(ctx context.Context, id, password string) error {
	u, err := s.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return fmt.Errorf("%w: current password is wrong", ErrInvalid)
	}
	return nil
}

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Store) CreateSession(ctx context.Context, userID, userAgent string) (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	exp := time.Now().Add(SessionTTL)
	err := s.db.WithContext(ctx).Create(&models.Session{TokenHash: tokenHash(token), UserID: userID, UserAgent: userAgent, ExpiresAt: exp}).Error
	return token, exp, err
}

// SessionUser resolves a cookie token to its user, extending long-lived sessions.
// The returned time is non-zero when the session was extended and the cookie should be reissued.
func (s *Store) SessionUser(ctx context.Context, token string) (*models.User, time.Time, error) {
	var sess models.Session
	err := s.db.WithContext(ctx).Preload("User").
		First(&sess, "token_hash = ? AND expires_at > now()", tokenHash(token)).Error
	if err != nil {
		return nil, time.Time{}, notFound(err, "session")
	}
	if sess.User.Disabled {
		return nil, time.Time{}, fmt.Errorf("session %w", ErrNotFound)
	}
	var renewed time.Time
	if time.Until(sess.ExpiresAt) < sessionRefreshAt {
		renewed = time.Now().Add(SessionTTL)
		s.db.WithContext(ctx).Model(&sess).Update("expires_at", renewed)
	}
	return &sess.User, renewed, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	return s.db.WithContext(ctx).Delete(&models.Session{}, "token_hash = ?", tokenHash(token)).Error
}

func (s *Store) PurgeExpiredSessions(ctx context.Context) error {
	return s.db.WithContext(ctx).Delete(&models.Session{}, "expires_at < now()").Error
}

// userNames maps user ids to display names, for "edited by" labels.
func (s *Store) userNames(ctx context.Context) map[string]string {
	var users []models.User
	s.db.WithContext(ctx).Select("id", "name").Find(&users)
	m := make(map[string]string, len(users))
	for _, u := range users {
		m[u.ID] = u.Name
	}
	return m
}

func nameOf(names map[string]string, id *string) string {
	if id == nil {
		return ""
	}
	return names[*id]
}
