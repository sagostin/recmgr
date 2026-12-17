package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// ---- Snapshots ---------------------------------------------------------------------

// snapshotText is the script as the customer reads it, one line per block, so a
// line diff of two snapshots shows what changed.
func snapshotText(pg PublicGreeting) string {
	var b strings.Builder
	for i, sec := range pg.Sections {
		if i > 0 {
			b.WriteString("\n")
		}
		if sec.Title != "" {
			b.WriteString("# " + sec.Title + "\n")
		}
		for _, bl := range sec.Blocks {
			if bl.Kind == script.KindPause {
				b.WriteString("[pause " + script.FormatDuration(bl.PauseMs) + "]\n")
			} else if bl.Kind == script.KindClip {
				b.WriteString("[audio: " + bl.Text + "]\n")
			} else {
				b.WriteString(bl.Text + "\n")
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// takeSnapshot freezes a greeting's text, details and (when fully recorded) its audio.
func (s *Store) takeSnapshot(ctx context.Context, requestID string, reviewID *string, side, greetingID, sourceID string) (models.Snapshot, error) {
	pg, err := s.PublicGreeting(ctx, greetingID)
	if err != nil {
		return models.Snapshot{}, err
	}
	vars := map[string]string{}
	for _, v := range pg.Variables {
		vars[v.Name] = v.Value
	}
	snap := models.Snapshot{ID: uuid.NewString(), RequestID: requestID, ReviewID: reviewID, Side: side,
		GreetingID: greetingID, SourceID: sourceID, Name: pg.Name, Text: snapshotText(pg), DurationMs: pg.DurationMs}
	snap.Variables.V = vars
	var pcm []byte
	if pg.Complete {
		var missing *MissingError
		pcm, _, err = s.Assemble(ctx, greetingID, -1)
		if err != nil && !errors.As(err, &missing) {
			return snap, err
		}
		snap.HasAudio = len(pcm) > 0
	}
	return snap, s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&snap).Error; err != nil {
			return err
		}
		if snap.HasAudio {
			return tx.Create(&models.SnapshotAudio{SnapshotID: snap.ID, PCM: pcm}).Error
		}
		return nil
	})
}

func (s *Store) projectGreetingIDs(ctx context.Context, projectID string) ([]string, error) {
	var ids []string
	err := s.db.WithContext(ctx).Model(&models.Greeting{}).Where("project_id = ?", projectID).Order("lower(name)").Pluck("id", &ids).Error
	return ids, err
}

// ---- Starting work on a request ----------------------------------------------------

type StartInput struct {
	Mode           string `json:"mode"` // in_place | new_greeting | clone_project
	Name           string `json:"name"` // the copy's or cloned project's name
	Recordings     *bool  `json:"recordings"`
	ApplyVariables bool   `json:"apply_variables"`
}

// StartWork records how a request will be made and keeps a "before" snapshot
// of what the customer has now, so a review can show what changed.
func (s *Store) StartWork(ctx context.Context, requestID string, in StartInput, userID string) (RequestView, error) {
	db := s.db.WithContext(ctx)
	var r models.ChangeRequest
	if err := db.First(&r, "id = ?", requestID).Error; err != nil {
		return RequestView{}, notFound(err, "request")
	}
	if r.WorkMode != "" {
		return RequestView{}, fmt.Errorf("%w: work on this request has already started", ErrConflict)
	}
	if r.GreetingID == nil {
		return RequestView{}, fmt.Errorf("%w: this request isn't about one greeting; make the change, then mark it done", ErrInvalid)
	}
	var g models.Greeting
	if err := db.Select("id", "name", "project_id", "customer_id").First(&g, "id = ?", *r.GreetingID).Error; err != nil {
		return RequestView{}, notFound(err, "greeting")
	}
	recordings := in.Recordings == nil || *in.Recordings
	name := strings.TrimSpace(in.Name)

	// What the customer has now.
	sources := []string{g.ID}
	if in.Mode == models.WorkCloneProject {
		if g.ProjectID == nil {
			return RequestView{}, fmt.Errorf("%w: this greeting isn't in a project; make a new version of the greeting instead", ErrInvalid)
		}
		ids, err := s.projectGreetingIDs(ctx, *g.ProjectID)
		if err != nil {
			return RequestView{}, err
		}
		sources = ids
	} else if in.Mode != models.WorkInPlace && in.Mode != models.WorkNewGreeting {
		return RequestView{}, fmt.Errorf("%w: unknown way to work %q", ErrInvalid, in.Mode)
	}
	if err := db.Where("request_id = ? AND side = 'before'", r.ID).Delete(&models.Snapshot{}).Error; err != nil {
		return RequestView{}, err
	}
	for _, id := range sources {
		if _, err := s.takeSnapshot(ctx, r.ID, nil, "before", id, id); err != nil {
			return RequestView{}, err
		}
	}

	upd := map[string]any{"work_mode": in.Mode, "status": models.RequestInProgress, "updated_at": time.Now()}
	targets := []string{g.ID} // greetings the suggested details go into
	switch in.Mode {
	case models.WorkInPlace:
		upd["target_greeting_id"] = g.ID
	case models.WorkNewGreeting:
		if name == "" {
			name = g.Name + " (revised)"
		}
		ids, err := s.CopyGreetings(ctx, []string{g.ID}, CopyOptions{Name: name, Recordings: recordings}, userID)
		if err != nil {
			return RequestView{}, err
		}
		upd["target_greeting_id"], targets = ids[0], ids
	case models.WorkCloneProject:
		var p models.Project
		if err := db.Select("name").First(&p, "id = ?", *g.ProjectID).Error; err != nil {
			return RequestView{}, notFound(err, "project")
		}
		if name == "" {
			name = p.Name + " (revised)"
		}
		pid, err := s.CloneProject(ctx, *g.ProjectID, CloneInput{Name: name, Recordings: recordings}, userID)
		if err != nil {
			return RequestView{}, err
		}
		var copyID string
		if err := db.Model(&models.Greeting{}).Where("project_id = ? AND source_greeting_id = ?", pid, g.ID).Limit(1).Pluck("id", &copyID).Error; err != nil {
			return RequestView{}, err
		}
		if targets, err = s.projectGreetingIDs(ctx, pid); err != nil {
			return RequestView{}, err
		}
		upd["target_project_id"], upd["target_greeting_id"] = pid, emptyToNil(&copyID)
	}

	if in.ApplyVariables && len(r.Variables.V) > 0 {
		if err := s.applyVariables(ctx, targets, r.Variables.V, in.Mode == models.WorkCloneProject, userID); err != nil {
			return RequestView{}, err
		}
	}
	if err := db.Model(&models.ChangeRequest{}).Where("id = ?", r.ID).Updates(upd).Error; err != nil {
		return RequestView{}, err
	}
	return s.GetRequest(ctx, r.ID)
}

// applyVariables sets suggested values on greetings. With onlyUsed, a greeting
// takes a value only if its script uses that variable or already has it.
func (s *Store) applyVariables(ctx context.Context, ids []string, vals map[string]string, onlyUsed bool, userID string) error {
	for _, id := range ids {
		g, err := s.getGreeting(ctx, id)
		if err != nil {
			return err
		}
		vars := maps.Clone(g.Variables.V)
		if vars == nil {
			vars = map[string]string{}
		}
		used := map[string]bool{}
		for _, n := range script.VariableNames(g.Script) {
			used[n] = true
		}
		changed := false
		for k, v := range vals {
			_, has := vars[k]
			if (!onlyUsed || has || used[k]) && vars[k] != v {
				vars[k], changed = v, true
			}
		}
		if !changed {
			continue
		}
		if err := s.UpdateGreeting(ctx, id, GreetingInput{Variables: &vars}, userID); err != nil {
			return err
		}
	}
	return nil
}

// ApplyRequestVariables copies a request's suggested values to where the change
// is being made: the original greeting, its new version, or the cloned project.
func (s *Store) ApplyRequestVariables(ctx context.Context, requestID, userID string) error {
	var r models.ChangeRequest
	if err := s.db.WithContext(ctx).First(&r, "id = ?", requestID).Error; err != nil {
		return notFound(err, "request")
	}
	if len(r.Variables.V) == 0 {
		return fmt.Errorf("%w: no values were suggested", ErrInvalid)
	}
	switch {
	case r.WorkMode == models.WorkCloneProject && r.TargetProjectID != nil:
		ids, err := s.projectGreetingIDs(ctx, *r.TargetProjectID)
		if err != nil {
			return err
		}
		return s.applyVariables(ctx, ids, r.Variables.V, true, userID)
	case r.TargetGreetingID != nil:
		return s.applyVariables(ctx, []string{*r.TargetGreetingID}, r.Variables.V, false, userID)
	case r.GreetingID != nil:
		return s.applyVariables(ctx, []string{*r.GreetingID}, r.Variables.V, false, userID)
	}
	return fmt.Errorf("%w: this request isn't about one greeting", ErrInvalid)
}

// ---- Reviews -----------------------------------------------------------------------

type ReviewInput struct {
	Message       string `json:"message"`
	ExpiresInDays *int   `json:"expires_in_days"`
}

type ReviewSummary struct {
	models.Review
	Items         int    `json:"items"`
	CreatedByName string `json:"created_by_name"`
}

// SendReview snapshots the changed greetings and makes a link for the customer
// to compare and approve. An earlier review still waiting is withdrawn.
func (s *Store) SendReview(ctx context.Context, requestID string, in ReviewInput, userID string) (models.Review, error) {
	db := s.db.WithContext(ctx)
	var r models.ChangeRequest
	if err := db.First(&r, "id = ?", requestID).Error; err != nil {
		return models.Review{}, notFound(err, "request")
	}
	if r.WorkMode == "" {
		return models.Review{}, fmt.Errorf("%w: start work on the request first", ErrInvalid)
	}
	var befores []models.Snapshot
	if err := db.Where("request_id = ? AND side = 'before' AND review_id IS NULL", r.ID).Order("created_at").Find(&befores).Error; err != nil {
		return models.Review{}, err
	}

	// Pair each original with the greeting that now holds its changes.
	type pair struct{ source, target string }
	var pairs []pair
	switch r.WorkMode {
	case models.WorkInPlace, models.WorkNewGreeting:
		if r.TargetGreetingID == nil {
			return models.Review{}, fmt.Errorf("%w: the greeting being changed was deleted", ErrInvalid)
		}
		if _, err := s.getGreeting(ctx, *r.TargetGreetingID); err != nil {
			return models.Review{}, fmt.Errorf("%w: the greeting being changed was deleted", ErrInvalid)
		}
		if len(befores) > 0 {
			pairs = append(pairs, pair{befores[0].SourceID, *r.TargetGreetingID})
		}
	case models.WorkCloneProject:
		if r.TargetProjectID == nil {
			return models.Review{}, fmt.Errorf("%w: the cloned project was deleted", ErrInvalid)
		}
		var gs []models.Greeting
		if err := db.Select("id", "source_greeting_id").Where("project_id = ?", *r.TargetProjectID).Order("lower(name)").Find(&gs).Error; err != nil {
			return models.Review{}, err
		}
		if len(gs) == 0 {
			return models.Review{}, fmt.Errorf("%w: the cloned project has no greetings", ErrInvalid)
		}
		for _, g := range gs {
			src := g.ID // a greeting added to the clone has no "before"
			if g.SourceGreetingID != nil {
				src = *g.SourceGreetingID
			}
			pairs = append(pairs, pair{src, g.ID})
		}
	}
	beforeBy := map[string]models.Snapshot{}
	for _, b := range befores {
		beforeBy[b.SourceID] = b
	}

	token, err := newToken()
	if err != nil {
		return models.Review{}, err
	}
	rv := models.Review{ID: uuid.NewString(), RequestID: r.ID, Token: token, Message: strings.TrimSpace(in.Message),
		Status: models.ReviewPending, CreatedBy: &userID}
	days := 14
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
	}
	if days < 0 || days > 365 {
		return rv, fmt.Errorf("%w: expiry must be between 0 and 365 days", ErrInvalid)
	}
	if days > 0 {
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		rv.ExpiresAt = &t
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Review{}).Where("request_id = ? AND status = ?", r.ID, models.ReviewPending).
			Update("status", models.ReviewWithdrawn).Error; err != nil {
			return err
		}
		return tx.Create(&rv).Error
	}); err != nil {
		return rv, err
	}

	kept := 0
	var unchanged []models.Snapshot
	for _, p := range pairs {
		after, err := s.takeSnapshot(ctx, r.ID, &rv.ID, "after", p.target, p.source)
		if err != nil {
			return rv, err
		}
		before, had := beforeBy[p.source]
		// A clone carries every greeting; show only the ones that changed, plus the one asked about.
		if r.WorkMode == models.WorkCloneProject && had && p.target != derefStr(r.TargetGreetingID) && sameSnapshot(before, after) {
			unchanged = append(unchanged, after)
			continue
		}
		kept++
	}
	for _, u := range unchanged {
		db.Delete(&models.Snapshot{}, "id = ?", u.ID)
	}
	if kept == 0 {
		db.Delete(&rv)
		return rv, fmt.Errorf("%w: nothing has changed yet", ErrInvalid)
	}
	if err := db.Model(&models.ChangeRequest{}).Where("id = ?", r.ID).
		Updates(map[string]any{"status": models.RequestInReview, "updated_at": time.Now()}).Error; err != nil {
		return rv, err
	}
	return rv, nil
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func sameSnapshot(a, b models.Snapshot) bool {
	return a.Name == b.Name && a.Text == b.Text && maps.Equal(a.Variables.V, b.Variables.V) && a.DurationMs == b.DurationMs
}

func (s *Store) ListReviews(ctx context.Context, requestID string) ([]ReviewSummary, error) {
	out := []ReviewSummary{}
	err := s.db.WithContext(ctx).Table("reviews r").
		Select("r.*, (SELECT count(*) FROM snapshots sn WHERE sn.review_id = r.id) AS items, COALESCE(u.name, '') AS created_by_name").
		Joins("LEFT JOIN users u ON u.id = r.created_by").
		Where("r.request_id = ?", requestID).Order("r.created_at DESC").Scan(&out).Error
	return out, err
}

func (s *Store) WithdrawReview(ctx context.Context, id string) error {
	var rv models.Review
	if err := s.db.WithContext(ctx).First(&rv, "id = ?", id).Error; err != nil {
		return notFound(err, "review")
	}
	if rv.Status != models.ReviewPending {
		return fmt.Errorf("%w: only a review that is waiting can be withdrawn", ErrInvalid)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&rv).Update("status", models.ReviewWithdrawn).Error; err != nil {
			return err
		}
		return tx.Model(&models.ChangeRequest{}).Where("id = ? AND status = ?", rv.RequestID, models.RequestInReview).
			Updates(map[string]any{"status": models.RequestInProgress, "updated_at": time.Now()}).Error
	})
}

// ---- The customer's side of a review ------------------------------------------------

// ReviewByToken finds a review the customer can open: not withdrawn or expired.
func (s *Store) ReviewByToken(ctx context.Context, token string) (*models.Review, error) {
	if token == "" || len(token) > 64 {
		return nil, fmt.Errorf("link %w", ErrNotFound)
	}
	var rv models.Review
	if err := s.db.WithContext(ctx).First(&rv, "token = ?", token).Error; err != nil {
		return nil, notFound(err, "link")
	}
	if rv.Status == models.ReviewWithdrawn {
		return nil, fmt.Errorf("%w: this review was replaced by a newer one; check your latest link", ErrExpired)
	}
	if rv.Status == models.ReviewPending && rv.ExpiresAt != nil && time.Now().After(*rv.ExpiresAt) {
		return nil, fmt.Errorf("%w: this link has expired; ask your contact for a new one", ErrExpired)
	}
	return &rv, nil
}

type SnapshotView struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Text       string            `json:"text"`
	Variables  map[string]string `json:"variables"`
	DurationMs int               `json:"duration_ms"`
	HasAudio   bool              `json:"has_audio"`
}

type ReviewItem struct {
	Name   string        `json:"name"`
	Before *SnapshotView `json:"before"` // nil for a greeting added by the change
	After  SnapshotView  `json:"after"`
}

type PublicReview struct {
	Status       string        `json:"status"`
	Message      string        `json:"message"`
	CustomerName string        `json:"customer_name"`
	SentBy       string        `json:"sent_by"`
	SentAt       time.Time     `json:"sent_at"`
	ExpiresAt    *time.Time    `json:"expires_at"`
	DecidedAt    *time.Time    `json:"decided_at"`
	DecidedName  string        `json:"decided_name"`
	DecisionNote string        `json:"decision_note"`
	Request      PublicRequest `json:"request"`
	Items        []ReviewItem  `json:"items"`
}

func snapView(s models.Snapshot) SnapshotView {
	v := SnapshotView{ID: s.ID, Name: s.Name, Text: s.Text, Variables: s.Variables.V, DurationMs: s.DurationMs, HasAudio: s.HasAudio}
	if v.Variables == nil {
		v.Variables = map[string]string{}
	}
	return v
}

func (s *Store) PublicReview(ctx context.Context, rv *models.Review) (PublicReview, error) {
	db := s.db.WithContext(ctx)
	out := PublicReview{Status: rv.Status, Message: rv.Message, SentAt: rv.CreatedAt, ExpiresAt: rv.ExpiresAt,
		DecidedAt: rv.DecidedAt, DecidedName: rv.DecidedName, DecisionNote: rv.DecisionNote, Items: []ReviewItem{}}
	if rv.CreatedBy != nil {
		out.SentBy = s.userNames(ctx)[*rv.CreatedBy]
	}
	var r models.ChangeRequest
	if err := db.Preload("Comments", func(db *gorm.DB) *gorm.DB { return db.Order("created_at") }).First(&r, "id = ?", rv.RequestID).Error; err != nil {
		return out, notFound(err, "request")
	}
	out.Request = publicRequest(r)
	if r.CustomerID != nil {
		var c models.Customer
		if db.Select("name").First(&c, "id = ?", *r.CustomerID).Error == nil {
			out.CustomerName = c.Name
		}
	}
	var afters, befores []models.Snapshot
	if err := db.Where("review_id = ?", rv.ID).Order("created_at").Find(&afters).Error; err != nil {
		return out, err
	}
	if err := db.Where("request_id = ? AND side = 'before' AND review_id IS NULL", rv.RequestID).Find(&befores).Error; err != nil {
		return out, err
	}
	beforeBy := map[string]models.Snapshot{}
	for _, b := range befores {
		beforeBy[b.SourceID] = b
	}
	// The greeting the request was about comes first.
	slices.SortStableFunc(afters, func(x, y models.Snapshot) int {
		xt, yt := x.GreetingID == derefStr(r.TargetGreetingID), y.GreetingID == derefStr(r.TargetGreetingID)
		switch {
		case xt && !yt:
			return -1
		case yt && !xt:
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	for _, a := range afters {
		it := ReviewItem{Name: a.Name, After: snapView(a)}
		if b, ok := beforeBy[a.SourceID]; ok {
			bv := snapView(b)
			it.Before = &bv
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

// ReviewSnapshotAudio returns the frozen audio for a snapshot shown by this review.
func (s *Store) ReviewSnapshotAudio(ctx context.Context, rv *models.Review, snapshotID string) ([]byte, error) {
	var snap models.Snapshot
	err := s.db.WithContext(ctx).
		Where("id = ? AND (review_id = ? OR (request_id = ? AND side = 'before' AND review_id IS NULL))", snapshotID, rv.ID, rv.RequestID).
		First(&snap).Error
	if err != nil {
		return nil, notFound(err, "recording")
	}
	var a models.SnapshotAudio
	if err := s.db.WithContext(ctx).First(&a, "snapshot_id = ?", snap.ID).Error; err != nil {
		return nil, notFound(err, "recording")
	}
	return a.PCM, nil
}

type DecisionInput struct {
	Approve bool   `json:"approve"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Note    string `json:"note"`
}

// DecideReview records the customer's answer. Approving closes the request and
// names the approved version in each greeting's history; asking for changes
// sends the request back to the team with their note.
func (s *Store) DecideReview(ctx context.Context, rv *models.Review, in DecisionInput) error {
	if rv.Status != models.ReviewPending {
		return fmt.Errorf("%w: this review has already been answered", ErrConflict)
	}
	in.Name, in.Email, in.Note = cut(in.Name, 120), normEmail(cut(in.Email, 200)), cut(in.Note, 5000)
	if in.Name == "" {
		return fmt.Errorf("%w: add your name", ErrInvalid)
	}
	if !in.Approve && in.Note == "" {
		return fmt.Errorf("%w: say what still needs changing", ErrInvalid)
	}
	now := time.Now()
	status, reqStatus := models.ReviewApproved, models.RequestDone
	body := "Approved the changes."
	if !in.Approve {
		status, reqStatus, body = models.ReviewChangesRequested, models.RequestInProgress, ""
	}
	if in.Note != "" {
		body = strings.TrimSpace(body + "\n" + in.Note)
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&models.Review{}).Where("id = ? AND status = ?", rv.ID, models.ReviewPending).Updates(map[string]any{
			"status": status, "decided_at": now, "decided_name": in.Name, "decided_email": in.Email, "decision_note": in.Note})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("%w: this review has already been answered", ErrConflict)
		}
		upd := map[string]any{"status": reqStatus, "updated_at": now, "resolved_by": nil, "resolved_at": nil}
		if in.Approve {
			upd["resolved_at"] = now
		}
		if err := tx.Model(&models.ChangeRequest{}).Where("id = ?", rv.RequestID).Updates(upd).Error; err != nil {
			return err
		}
		return tx.Create(&models.RequestComment{ID: uuid.NewString(), RequestID: rv.RequestID, Author: "customer", AuthorName: in.Name, Body: body}).Error
	})
	if err != nil || !in.Approve {
		return err
	}
	// Name the approved version on each greeting the review showed.
	var afters []models.Snapshot
	s.db.WithContext(ctx).Where("review_id = ?", rv.ID).Find(&afters)
	label := cut("Approved by "+in.Name+" "+now.Format("2 Jan 2006"), 60)
	for _, a := range afters {
		var rev models.Revision
		if s.db.WithContext(ctx).Where("greeting_id = ?", a.GreetingID).Order("number DESC").First(&rev).Error == nil {
			s.LabelRevision(ctx, a.GreetingID, rev.ID, label)
		}
	}
	return nil
}

// TouchReview counts a visit.
func (s *Store) TouchReview(ctx context.Context, id string) {
	s.db.WithContext(ctx).Model(&models.Review{}).Where("id = ?", id).Update("views", gorm.Expr("views + 1"))
}

// pendingReviewTokens maps request ids to the token of the review waiting on the customer.
func (s *Store) pendingReviewTokens(ctx context.Context, requestIDs []string) map[string]string {
	out := map[string]string{}
	if len(requestIDs) == 0 {
		return out
	}
	var rs []models.Review
	s.db.WithContext(ctx).Select("request_id", "token", "expires_at").
		Where("request_id IN ? AND status = ?", requestIDs, models.ReviewPending).Find(&rs)
	for _, r := range rs {
		if r.ExpiresAt == nil || time.Now().Before(*r.ExpiresAt) {
			out[r.RequestID] = r.Token
		}
	}
	return out
}
