package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/mail"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// ---- Share links -------------------------------------------------------------------

type ShareInput struct {
	CustomerID    *string   `json:"customer_id"`
	Scope         string    `json:"scope"`
	ProjectID     *string   `json:"project_id"`
	GreetingIDs   []string  `json:"greeting_ids"`
	Title         *string   `json:"title"`
	Message       *string   `json:"message"`
	AllowRequests *bool     `json:"allow_requests"`
	AllowedEmails *[]string `json:"allowed_emails"`
	// ExpiresInDays sets the expiry from now; 0 means the link never expires.
	ExpiresInDays *int  `json:"expires_in_days"`
	Revoked       *bool `json:"revoked"`
}

func newToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func cleanEmails(in []string) ([]string, error) {
	out := []string{}
	for _, e := range in {
		for _, part := range strings.FieldsFunc(e, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == ' ' }) {
			part = normEmail(part)
			if part == "" {
				continue
			}
			// "@example.com" allows a whole domain.
			if strings.HasPrefix(part, "@") && strings.Contains(part[1:], ".") {
				if !slices.Contains(out, part) {
					out = append(out, part)
				}
				continue
			}
			if _, err := mail.ParseAddress(part); err != nil || !strings.Contains(part, "@") {
				return nil, fmt.Errorf("%w: %q is not an email address", ErrInvalid, part)
			}
			if !slices.Contains(out, part) {
				out = append(out, part)
			}
		}
	}
	return out, nil
}

// EmailAllowed reports whether email may open a link with this allowlist.
func EmailAllowed(allowed []string, email string) bool {
	if len(allowed) == 0 {
		return true
	}
	email = normEmail(email)
	if email == "" {
		return false
	}
	for _, a := range allowed {
		if a == email || (strings.HasPrefix(a, "@") && strings.HasSuffix(email, a)) {
			return true
		}
	}
	return false
}

func applyShareInput(l *models.ShareLink, in ShareInput) error {
	if in.Title != nil {
		l.Title = strings.TrimSpace(*in.Title)
	}
	if in.Message != nil {
		l.Message = strings.TrimSpace(*in.Message)
	}
	if in.AllowRequests != nil {
		l.AllowRequests = *in.AllowRequests
	}
	if in.AllowedEmails != nil {
		emails, err := cleanEmails(*in.AllowedEmails)
		if err != nil {
			return err
		}
		l.AllowedEmails.V = emails
	}
	if in.ExpiresInDays != nil {
		switch d := *in.ExpiresInDays; {
		case d < 0 || d > 3650:
			return fmt.Errorf("%w: expiry must be between 0 and 3650 days", ErrInvalid)
		case d == 0:
			l.ExpiresAt = nil
		default:
			t := time.Now().Add(time.Duration(d) * 24 * time.Hour)
			l.ExpiresAt = &t
		}
	}
	if in.Revoked != nil {
		if *in.Revoked && l.RevokedAt == nil {
			t := time.Now()
			l.RevokedAt = &t
		} else if !*in.Revoked {
			l.RevokedAt = nil
		}
	}
	return nil
}

func (s *Store) CreateShare(ctx context.Context, in ShareInput, userID string) (models.ShareLink, error) {
	token, err := newToken()
	if err != nil {
		return models.ShareLink{}, err
	}
	l := models.ShareLink{ID: uuid.NewString(), Token: token, Scope: in.Scope, AllowRequests: true, CreatedBy: &userID}
	l.GreetingIDs.V = []string{}
	l.AllowedEmails.V = []string{}
	db := s.db.WithContext(ctx)
	defaultTitle := ""
	switch in.Scope {
	case models.ShareProject:
		if in.ProjectID == nil || *in.ProjectID == "" {
			return l, fmt.Errorf("%w: choose a project to share", ErrInvalid)
		}
		var p models.Project
		if err := db.First(&p, "id = ?", *in.ProjectID).Error; err != nil {
			return l, notFound(err, "project")
		}
		l.ProjectID, l.CustomerID, defaultTitle = &p.ID, p.CustomerID, p.Name
	case models.ShareGreetings:
		if len(in.GreetingIDs) == 0 {
			return l, fmt.Errorf("%w: choose at least one greeting to share", ErrInvalid)
		}
		var gs []models.Greeting
		if err := db.Select("id", "name", "customer_id").Where("id IN ?", in.GreetingIDs).Find(&gs).Error; err != nil {
			return l, err
		}
		if len(gs) != len(in.GreetingIDs) {
			return l, fmt.Errorf("greeting %w", ErrNotFound)
		}
		customers := map[string]bool{}
		for _, g := range gs {
			if g.CustomerID != nil {
				customers[*g.CustomerID] = true
				l.CustomerID = g.CustomerID
			} else {
				customers[""] = true
			}
		}
		if len(customers) > 1 {
			return l, fmt.Errorf("%w: share one customer's greetings at a time", ErrInvalid)
		}
		l.GreetingIDs.V = in.GreetingIDs
		if len(gs) == 1 {
			defaultTitle = gs[0].Name
		} else {
			defaultTitle = fmt.Sprintf("%d greetings", len(gs))
		}
	case models.ShareCustomer:
		if in.CustomerID == nil || *in.CustomerID == "" {
			return l, fmt.Errorf("%w: choose a customer to share", ErrInvalid)
		}
		var c models.Customer
		if err := db.Select("id", "name").First(&c, "id = ?", *in.CustomerID).Error; err != nil {
			return l, notFound(err, "customer")
		}
		l.CustomerID, defaultTitle = &c.ID, c.Name+" greetings"
	default:
		return l, fmt.Errorf("%w: unknown share scope %q", ErrInvalid, in.Scope)
	}
	if in.ExpiresInDays == nil {
		d := 30
		in.ExpiresInDays = &d
	}
	in.Revoked = nil
	if err := applyShareInput(&l, in); err != nil {
		return l, err
	}
	if l.Title == "" {
		l.Title = defaultTitle
	}
	if err := db.Create(&l).Error; err != nil {
		return l, err
	}
	return s.GetShare(ctx, l.ID)
}

func (s *Store) UpdateShare(ctx context.Context, id string, in ShareInput) (models.ShareLink, error) {
	var l models.ShareLink
	if err := s.db.WithContext(ctx).First(&l, "id = ?", id).Error; err != nil {
		return l, notFound(err, "share link")
	}
	if err := applyShareInput(&l, in); err != nil {
		return l, err
	}
	if l.Title == "" {
		return l, fmt.Errorf("%w: a title is required", ErrInvalid)
	}
	if err := s.db.WithContext(ctx).Model(&l).
		Select("title", "message", "allow_requests", "allowed_emails", "expires_at", "revoked_at", "updated_at").Updates(&l).Error; err != nil {
		return l, err
	}
	return s.GetShare(ctx, id)
}

func (s *Store) DeleteShare(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.ShareLink{}, "id = ?", id).Error
}

func (s *Store) GetShare(ctx context.Context, id string) (models.ShareLink, error) {
	var l models.ShareLink
	if err := s.db.WithContext(ctx).First(&l, "id = ?", id).Error; err != nil {
		return l, notFound(err, "share link")
	}
	s.nameShares(ctx, []*models.ShareLink{&l})
	return l, nil
}

type ShareFilter struct{ CustomerID, ProjectID, GreetingID string }

func (s *Store) ListShares(ctx context.Context, f ShareFilter) ([]models.ShareLink, error) {
	q := s.db.WithContext(ctx).Order("created_at DESC")
	if f.CustomerID != "" {
		q = q.Where("customer_id = ?", f.CustomerID)
	}
	if f.ProjectID != "" {
		q = q.Where("project_id = ?", f.ProjectID)
	}
	if f.GreetingID != "" {
		q = q.Where(`greeting_ids @> jsonb_build_array(?::text)
			OR project_id = (SELECT project_id FROM greetings WHERE id = ?)
			OR (scope = 'customer' AND customer_id = (SELECT customer_id FROM greetings WHERE id = ?))`, f.GreetingID, f.GreetingID, f.GreetingID)
	}
	out := []models.ShareLink{}
	if err := q.Find(&out).Error; err != nil {
		return nil, err
	}
	ptrs := make([]*models.ShareLink, len(out))
	for i := range out {
		ptrs[i] = &out[i]
	}
	s.nameShares(ctx, ptrs)
	return out, nil
}

func (s *Store) nameShares(ctx context.Context, ls []*models.ShareLink) {
	if len(ls) == 0 {
		return
	}
	names := s.userNames(ctx)
	var cs []models.Customer
	s.db.WithContext(ctx).Select("id", "name").Find(&cs)
	cn := map[string]string{}
	for _, c := range cs {
		cn[c.ID] = c.Name
	}
	var ps []models.Project
	s.db.WithContext(ctx).Select("id", "name").Find(&ps)
	pn := map[string]string{}
	for _, p := range ps {
		pn[p.ID] = p.Name
	}
	for _, l := range ls {
		l.CreatedByName = nameOf(names, l.CreatedBy)
		if l.CustomerID != nil {
			l.CustomerName = cn[*l.CustomerID]
		}
		if l.ProjectID != nil {
			l.ProjectName = pn[*l.ProjectID]
		}
	}
}

// ShareByToken finds an open link. A revoked or expired link returns ErrExpired.
func (s *Store) ShareByToken(ctx context.Context, token string) (*models.ShareLink, error) {
	if token == "" || len(token) > 64 {
		return nil, fmt.Errorf("link %w", ErrNotFound)
	}
	var l models.ShareLink
	if err := s.db.WithContext(ctx).First(&l, "token = ?", token).Error; err != nil {
		return nil, notFound(err, "link")
	}
	if !l.Active(time.Now()) {
		return nil, fmt.Errorf("%w: this link has expired; ask your contact for a new one", ErrExpired)
	}
	return &l, nil
}

// TouchShare counts a visit.
func (s *Store) TouchShare(ctx context.Context, id string) {
	s.db.WithContext(ctx).Model(&models.ShareLink{}).Where("id = ?", id).
		Updates(map[string]any{"views": gorm.Expr("views + 1"), "last_viewed_at": time.Now()})
}

// SharedGreetingIDs lists what a link shows, as it is now.
func (s *Store) SharedGreetingIDs(ctx context.Context, l *models.ShareLink) ([]string, error) {
	q := s.db.WithContext(ctx).Model(&models.Greeting{}).Order("lower(name)")
	switch l.Scope {
	case models.ShareGreetings:
		if len(l.GreetingIDs.V) == 0 {
			return nil, nil
		}
		q = q.Where("id IN ?", l.GreetingIDs.V)
	case models.ShareProject:
		if l.ProjectID == nil {
			return nil, nil
		}
		q = q.Where("project_id = ?", *l.ProjectID)
	case models.ShareCustomer:
		if l.CustomerID == nil {
			return nil, nil
		}
		q = q.Where("customer_id = ?", *l.CustomerID)
	}
	var ids []string
	return ids, q.Pluck("id", &ids).Error
}

// SharedGreeting checks that a link shows a greeting.
func (s *Store) SharedGreeting(ctx context.Context, l *models.ShareLink, greetingID string) error {
	ids, err := s.SharedGreetingIDs(ctx, l)
	if err != nil {
		return err
	}
	if !slices.Contains(ids, greetingID) {
		return fmt.Errorf("greeting %w", ErrNotFound)
	}
	return nil
}

// ---- What the customer sees ---------------------------------------------------------

type PublicBlock struct {
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	PauseMs int    `json:"pause_ms"`
}

type PublicSection struct {
	Index      int           `json:"index"`
	Title      string        `json:"title"`
	DurationMs int           `json:"duration_ms"`
	Complete   bool          `json:"complete"`
	Blocks     []PublicBlock `json:"blocks"`
}

type PublicVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type PublicGreeting struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	ProjectName string           `json:"project_name"`
	Tags        []string         `json:"tags"`
	Version     int              `json:"version"`
	UpdatedAt   time.Time        `json:"updated_at"`
	DurationMs  int              `json:"duration_ms"`
	Complete    bool             `json:"complete"` // every block has a recording, so it can be played
	Updating    bool             `json:"updating"` // some recordings are older than the text shown
	Variables   []PublicVariable `json:"variables"`
	Sections    []PublicSection  `json:"sections"`
}

type PublicShare struct {
	Title         string           `json:"title"`
	Message       string           `json:"message"`
	CustomerName  string           `json:"customer_name"`
	SharedBy      string           `json:"shared_by"`
	ExpiresAt     *time.Time       `json:"expires_at"`
	AllowRequests bool             `json:"allow_requests"`
	Email         string           `json:"email"`
	Greetings     []PublicGreeting `json:"greetings"`
	Requests      []PublicRequest  `json:"requests"`
}

type PublicComment struct {
	Author     string    `json:"author"`
	AuthorName string    `json:"author_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

type PublicRequest struct {
	ID           string            `json:"id"`
	Number       int               `json:"number"`
	GreetingID   *string           `json:"greeting_id"`
	GreetingName string            `json:"greeting_name"`
	Status       string            `json:"status"`
	Name         string            `json:"requester_name"`
	Message      string            `json:"message"`
	Section      string            `json:"section"`
	Quote        string            `json:"quote"`
	Variables    map[string]string `json:"variables"`
	CreatedAt    time.Time         `json:"created_at"`
	ResolvedAt   *time.Time        `json:"resolved_at"`
	Comments     []PublicComment   `json:"comments"`
	ReviewToken  string            `json:"review_token,omitempty"` // a review waiting for their answer
}

func publicRequest(r models.ChangeRequest) PublicRequest {
	pr := PublicRequest{ID: r.ID, Number: r.Number, GreetingID: r.GreetingID, GreetingName: r.GreetingName, Status: r.Status,
		Name: r.RequesterName, Message: r.Message, Section: r.Section, Quote: r.Quote, Variables: r.Variables.V,
		CreatedAt: r.CreatedAt, ResolvedAt: r.ResolvedAt, Comments: []PublicComment{}}
	for _, c := range r.Comments {
		pr.Comments = append(pr.Comments, PublicComment{Author: c.Author, AuthorName: c.AuthorName, Body: c.Body, CreatedAt: c.CreatedAt})
	}
	return pr
}

// Studio audio tags such as [laughs] mean nothing to a customer reading along.
var studioTag = regexp.MustCompile(`\s*\[[^\]\n]{1,40}\]\s*`)

func readable(text string, vars map[string]string) string {
	t := script.ApplyVariables(text, vars)
	t = studioTag.ReplaceAllString(t, " ")
	return strings.TrimSpace(t)
}

func (s *Store) PublicGreeting(ctx context.Context, id string) (PublicGreeting, error) {
	v, err := s.GreetingView(ctx, id)
	if err != nil {
		return PublicGreeting{}, err
	}
	pg := PublicGreeting{ID: v.ID, Name: v.Name, ProjectName: v.ProjectName, Tags: v.Tags.V, Version: v.Version,
		UpdatedAt: v.UpdatedAt, DurationMs: v.Summary.DurationMs, Complete: v.Summary.Speech > 0,
		Updating:  v.Summary.Stale+v.Summary.Generating > 0,
		Variables: []PublicVariable{}, Sections: []PublicSection{}}
	if pg.Tags == nil {
		pg.Tags = []string{}
	}
	for _, name := range script.VariableNames(v.Script) {
		pg.Variables = append(pg.Variables, PublicVariable{Name: name, Value: v.Variables.V[name]})
	}
	for _, sec := range v.Sections {
		ps := PublicSection{Index: sec.Index, Title: sec.Title, DurationMs: sec.DurationMs, Complete: true, Blocks: []PublicBlock{}}
		for _, b := range sec.Blocks {
			if (b.Kind == script.KindSpeech && b.CurrentTakeID == nil) || (b.Kind == script.KindClip && b.FileID == "") {
				ps.Complete, pg.Complete = false, false
			}
			pb := PublicBlock{Kind: b.Kind, PauseMs: b.PauseMs}
			switch b.Kind {
			case script.KindSpeech:
				pb.Text = readable(b.Text, v.Variables.V)
			case script.KindClip:
				pb.Text = strings.TrimSuffix(b.Text, path.Ext(b.Text)) // a sound, named for the customer
			}
			ps.Blocks = append(ps.Blocks, pb)
		}
		pg.Sections = append(pg.Sections, ps)
	}
	return pg, nil
}

func (s *Store) PublicShare(ctx context.Context, l *models.ShareLink, email string) (PublicShare, error) {
	out := PublicShare{Title: l.Title, Message: l.Message, ExpiresAt: l.ExpiresAt, AllowRequests: l.AllowRequests,
		Email: email, Greetings: []PublicGreeting{}, Requests: []PublicRequest{}}
	if l.CustomerID != nil {
		var c models.Customer
		if s.db.WithContext(ctx).Select("name").First(&c, "id = ?", *l.CustomerID).Error == nil {
			out.CustomerName = c.Name
		}
	}
	if l.CreatedBy != nil {
		out.SharedBy = s.userNames(ctx)[*l.CreatedBy]
	}
	ids, err := s.SharedGreetingIDs(ctx, l)
	if err != nil {
		return out, err
	}
	for _, id := range ids {
		g, err := s.PublicGreeting(ctx, id)
		if err != nil {
			return out, err
		}
		out.Greetings = append(out.Greetings, g)
	}
	out.Requests, err = s.publicRequests(ctx, l.ID)
	return out, err
}

func (s *Store) publicRequests(ctx context.Context, linkID string) ([]PublicRequest, error) {
	var rs []models.ChangeRequest
	if err := s.db.WithContext(ctx).Preload("Comments", func(db *gorm.DB) *gorm.DB { return db.Order("created_at") }).
		Where("share_link_id = ?", linkID).Order("created_at DESC").Find(&rs).Error; err != nil {
		return nil, err
	}
	ids := make([]string, len(rs))
	for i, r := range rs {
		ids[i] = r.ID
	}
	tokens := s.pendingReviewTokens(ctx, ids)
	out := make([]PublicRequest, 0, len(rs))
	for _, r := range rs {
		pr := publicRequest(r)
		pr.ReviewToken = tokens[r.ID]
		out = append(out, pr)
	}
	return out, nil
}
