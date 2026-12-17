package store

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
)

// ---- Change requests ------------------------------------------------------------

type RequestInput struct {
	CustomerID *string           `json:"customer_id"`
	GreetingID *string           `json:"greeting_id"`
	Name       string            `json:"name"`
	Email      string            `json:"email"`
	Message    string            `json:"message"`
	Section    string            `json:"section"`
	Quote      string            `json:"quote"`
	Variables  map[string]string `json:"variables"`
}

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func (in *RequestInput) clean() error {
	in.Name = cut(in.Name, 120)
	in.Email = normEmail(cut(in.Email, 200))
	in.Message = cut(in.Message, 5000)
	in.Section = cut(in.Section, 200)
	in.Quote = cut(in.Quote, 2000)
	vars := map[string]string{}
	for k, v := range in.Variables {
		k, v = cut(k, 80), cut(v, 1000)
		if k != "" && len(vars) < 50 {
			vars[k] = v
		}
	}
	in.Variables = vars
	if in.Message == "" && len(vars) == 0 {
		return fmt.Errorf("%w: describe the change you'd like", ErrInvalid)
	}
	return nil
}

// createRequest numbers the request (#1, #2…) and saves it.
func (s *Store) createRequest(ctx context.Context, r *models.ChangeRequest) error {
	r.ID = uuid.NewString()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext('change_request_number'))").Error; err != nil {
			return err
		}
		if err := tx.Model(&models.ChangeRequest{}).Select("COALESCE(MAX(number), 0) + 1").Scan(&r.Number).Error; err != nil {
			return err
		}
		return tx.Create(r).Error
	})
}

func (s *Store) fillGreeting(ctx context.Context, r *models.ChangeRequest, greetingID *string) error {
	if greetingID == nil || *greetingID == "" {
		return nil
	}
	var g models.Greeting
	if err := s.db.WithContext(ctx).Select("id", "name", "customer_id", "version").First(&g, "id = ?", *greetingID).Error; err != nil {
		return notFound(err, "greeting")
	}
	r.GreetingID, r.GreetingName, r.GreetingVer = &g.ID, g.Name, g.Version
	if r.CustomerID == nil {
		r.CustomerID = g.CustomerID
	}
	return nil
}

// CreatePublicRequest records a request sent from a share link.
func (s *Store) CreatePublicRequest(ctx context.Context, l *models.ShareLink, in RequestInput) (models.ChangeRequest, error) {
	r := models.ChangeRequest{CustomerID: l.CustomerID, ShareLinkID: &l.ID, Source: "customer", Status: models.RequestOpen}
	if !l.AllowRequests {
		return r, fmt.Errorf("%w: requests are turned off for this link", ErrInvalid)
	}
	if err := in.clean(); err != nil {
		return r, err
	}
	if in.Name == "" {
		return r, fmt.Errorf("%w: add your name so we know who asked", ErrInvalid)
	}
	if in.GreetingID != nil && *in.GreetingID != "" {
		if err := s.SharedGreeting(ctx, l, *in.GreetingID); err != nil {
			return r, err
		}
	}
	if err := s.fillGreeting(ctx, &r, in.GreetingID); err != nil {
		return r, err
	}
	r.RequesterName, r.RequesterEmail, r.Message, r.Section, r.Quote = in.Name, in.Email, in.Message, in.Section, in.Quote
	r.Variables.V = in.Variables
	return r, s.createRequest(ctx, &r)
}

// CreateRequest logs a request the team took by phone or email.
func (s *Store) CreateRequest(ctx context.Context, in RequestInput, userID string) (models.ChangeRequest, error) {
	r := models.ChangeRequest{CustomerID: in.CustomerID, Source: "staff", Status: models.RequestOpen, CreatedBy: &userID}
	if err := in.clean(); err != nil {
		return r, err
	}
	if err := s.fillGreeting(ctx, &r, in.GreetingID); err != nil {
		return r, err
	}
	if r.CustomerID == nil || *r.CustomerID == "" {
		return r, fmt.Errorf("%w: choose the customer who asked", ErrInvalid)
	}
	r.RequesterName, r.RequesterEmail, r.Message, r.Section, r.Quote = in.Name, in.Email, in.Message, in.Section, in.Quote
	r.Variables.V = in.Variables
	return r, s.createRequest(ctx, &r)
}

type RequestView struct {
	models.ChangeRequest
	TargetGreetingName string          `json:"target_greeting_name"`
	TargetProjectName  string          `json:"target_project_name"`
	Reviews            []ReviewSummary `json:"reviews,omitempty" gorm:"-"`
	CustomerName       string          `json:"customer_name"`
	ShareTitle         string          `json:"share_title"`
	CreatedByName      string          `json:"created_by_name"`
	ResolvedByName     string          `json:"resolved_by_name"`
	CommentCount       int             `json:"comment_count"`
}

type RequestFilter struct{ Status, CustomerID, GreetingID, ProjectID, ShareLinkID string }

func (s *Store) ListRequests(ctx context.Context, f RequestFilter) ([]RequestView, error) {
	q := s.db.WithContext(ctx).Table("change_requests r").
		Select(`r.*, COALESCE(c.name, '') AS customer_name, COALESCE(l.title, '') AS share_title,
			(SELECT count(*) FROM request_comments rc WHERE rc.request_id = r.id) AS comment_count`).
		Joins("LEFT JOIN customers c ON c.id = r.customer_id").
		Joins("LEFT JOIN share_links l ON l.id = r.share_link_id").
		Order("CASE r.status WHEN 'open' THEN 0 WHEN 'in_progress' THEN 1 ELSE 2 END, r.created_at DESC")
	switch f.Status {
	case "":
	case "active":
		q = q.Where("r.status IN ('open','in_progress','in_review')")
	case "closed":
		q = q.Where("r.status IN ('done','declined')")
	default:
		q = q.Where("r.status = ?", f.Status)
	}
	if f.CustomerID != "" {
		q = q.Where("r.customer_id = ?", f.CustomerID)
	}
	if f.GreetingID != "" {
		q = q.Where("r.greeting_id = ?", f.GreetingID)
	}
	if f.ProjectID != "" {
		q = q.Where("r.greeting_id IN (SELECT id FROM greetings WHERE project_id = ?) OR l.project_id = ?", f.ProjectID, f.ProjectID)
	}
	if f.ShareLinkID != "" {
		q = q.Where("r.share_link_id = ?", f.ShareLinkID)
	}
	out := []RequestView{}
	if err := q.Limit(500).Scan(&out).Error; err != nil {
		return nil, err
	}
	names := s.userNames(ctx)
	for i := range out {
		out[i].CreatedByName = nameOf(names, out[i].CreatedBy)
		out[i].ResolvedByName = nameOf(names, out[i].ResolvedBy)
	}
	return out, nil
}

func (s *Store) GetRequest(ctx context.Context, id string) (RequestView, error) {
	var r models.ChangeRequest
	if err := s.db.WithContext(ctx).Preload("Comments", func(db *gorm.DB) *gorm.DB { return db.Order("created_at") }).
		First(&r, "id = ?", id).Error; err != nil {
		return RequestView{}, notFound(err, "request")
	}
	if r.Comments == nil {
		r.Comments = []models.RequestComment{}
	}
	names := s.userNames(ctx)
	v := RequestView{ChangeRequest: r, CommentCount: len(r.Comments),
		CreatedByName: nameOf(names, r.CreatedBy), ResolvedByName: nameOf(names, r.ResolvedBy)}
	if r.CustomerID != nil {
		var c models.Customer
		if s.db.WithContext(ctx).Select("name").First(&c, "id = ?", *r.CustomerID).Error == nil {
			v.CustomerName = c.Name
		}
	}
	if r.ShareLinkID != nil {
		var l models.ShareLink
		if s.db.WithContext(ctx).Select("title").First(&l, "id = ?", *r.ShareLinkID).Error == nil {
			v.ShareTitle = l.Title
		}
	}
	if r.TargetGreetingID != nil {
		var g models.Greeting
		if s.db.WithContext(ctx).Select("name").First(&g, "id = ?", *r.TargetGreetingID).Error == nil {
			v.TargetGreetingName = g.Name
		} else {
			v.TargetGreetingID = nil
		}
	}
	if r.TargetProjectID != nil {
		var p models.Project
		if s.db.WithContext(ctx).Select("name").First(&p, "id = ?", *r.TargetProjectID).Error == nil {
			v.TargetProjectName = p.Name
		} else {
			v.TargetProjectID = nil
		}
	}
	var err error
	if v.Reviews, err = s.ListReviews(ctx, r.ID); err != nil {
		return v, err
	}
	return v, nil
}

// SetRequestStatus moves a request along; done and declined record who closed it.
func (s *Store) SetRequestStatus(ctx context.Context, id, status, userID string) (RequestView, error) {
	switch status {
	case models.RequestOpen, models.RequestInProgress, models.RequestInReview, models.RequestDone, models.RequestDeclined:
	default:
		return RequestView{}, fmt.Errorf("%w: unknown status %q", ErrInvalid, status)
	}
	upd := map[string]any{"status": status, "updated_at": time.Now(), "resolved_by": nil, "resolved_at": nil}
	if status == models.RequestDone || status == models.RequestDeclined {
		upd["resolved_by"], upd["resolved_at"] = userID, time.Now()
	}
	res := s.db.WithContext(ctx).Model(&models.ChangeRequest{}).Where("id = ?", id).Updates(upd)
	if res.Error != nil {
		return RequestView{}, res.Error
	}
	if res.RowsAffected == 0 {
		return RequestView{}, fmt.Errorf("request %w", ErrNotFound)
	}
	return s.GetRequest(ctx, id)
}

func (s *Store) DeleteRequest(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.ChangeRequest{}, "id = ?", id).Error
}

// AddComment adds a message to a request. author is "staff" or "customer".
func (s *Store) AddComment(ctx context.Context, requestID, author, authorName string, userID *string, body string) (models.RequestComment, error) {
	c := models.RequestComment{ID: uuid.NewString(), RequestID: requestID, Author: author, AuthorName: cut(authorName, 120), UserID: userID, Body: cut(body, 5000)}
	if c.Body == "" {
		return c, fmt.Errorf("%w: write a message first", ErrInvalid)
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r models.ChangeRequest
		if err := tx.Select("id", "status").First(&r, "id = ?", requestID).Error; err != nil {
			return notFound(err, "request")
		}
		if err := tx.Create(&c).Error; err != nil {
			return err
		}
		upd := map[string]any{"updated_at": time.Now()}
		// A customer replying to a closed request opens it again.
		if author == "customer" && (r.Status == models.RequestDone || r.Status == models.RequestDeclined) {
			upd["status"], upd["resolved_by"], upd["resolved_at"] = models.RequestOpen, nil, nil
		}
		return tx.Model(&models.ChangeRequest{}).Where("id = ?", requestID).Updates(upd).Error
	})
	return c, err
}

// PublicRequestOnLink checks that a request was sent from this link.
func (s *Store) PublicRequestOnLink(ctx context.Context, linkID, requestID string) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&models.ChangeRequest{}).Where("id = ? AND share_link_id = ?", requestID, linkID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("request %w", ErrNotFound)
	}
	return nil
}

type RequestCounts struct {
	Open       int64 `json:"open"`
	InProgress int64 `json:"in_progress"`
}

func (s *Store) CountRequests(ctx context.Context) (RequestCounts, error) {
	var c RequestCounts
	err := s.db.WithContext(ctx).Model(&models.ChangeRequest{}).
		Select("count(*) FILTER (WHERE status = 'open') AS open, count(*) FILTER (WHERE status = 'in_progress') AS in_progress").
		Scan(&c).Error
	return c, err
}
