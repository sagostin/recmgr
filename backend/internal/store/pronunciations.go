package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// PronScope names where pronunciations apply. Set the narrowest one you have:
// a greeting brings in its project and customer, a project its customer.
type PronScope struct {
	CustomerID, ProjectID, GreetingID string
}

// Pronunciation levels, narrowest first. For the same word the narrowest wins.
const (
	LevelGreeting = "greeting"
	LevelProject  = "project"
	LevelCustomer = "customer"
	LevelShared   = "shared"
)

func pronLevel(p models.Pronunciation) string {
	switch {
	case p.GreetingID != nil:
		return LevelGreeting
	case p.ProjectID != nil:
		return LevelProject
	case p.CustomerID != nil:
		return LevelCustomer
	}
	return LevelShared
}

func levelRank(l string) int {
	return map[string]int{LevelGreeting: 0, LevelProject: 1, LevelCustomer: 2, LevelShared: 3}[l]
}

// resolve fills in the project and customer a greeting or project belongs to.
func (s *Store) resolvePronScope(db *gorm.DB, sc PronScope) (PronScope, error) {
	if sc.GreetingID != "" {
		var g models.Greeting
		if err := db.Select("id", "customer_id", "project_id").First(&g, "id = ?", sc.GreetingID).Error; err != nil {
			return sc, notFound(err, "greeting")
		}
		sc.ProjectID, sc.CustomerID = deref(g.ProjectID), deref(g.CustomerID)
	}
	if sc.ProjectID != "" && sc.CustomerID == "" {
		var p models.Project
		if err := db.Select("id", "customer_id").First(&p, "id = ?", sc.ProjectID).Error; err != nil {
			return sc, notFound(err, "project")
		}
		sc.CustomerID = deref(p.CustomerID)
	}
	return sc, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ListPronunciations returns every entry that applies within a scope (shared,
// plus the customer's, project's and greeting's own), narrowest level first,
// then by word. With all set it returns every entry there is.
func (s *Store) ListPronunciations(ctx context.Context, sc PronScope, all bool) ([]models.Pronunciation, error) {
	db := s.db.WithContext(ctx)
	out := []models.Pronunciation{}
	q := db.Model(&models.Pronunciation{})
	if !all {
		var err error
		if sc, err = s.resolvePronScope(db, sc); err != nil {
			return nil, err
		}
		cond := "(customer_id IS NULL AND project_id IS NULL AND greeting_id IS NULL)"
		args := []any{}
		if sc.CustomerID != "" {
			cond += " OR customer_id = ?"
			args = append(args, sc.CustomerID)
		}
		if sc.ProjectID != "" {
			cond += " OR project_id = ?"
			args = append(args, sc.ProjectID)
		}
		if sc.GreetingID != "" {
			cond += " OR greeting_id = ?"
			args = append(args, sc.GreetingID)
		}
		q = q.Where(cond, args...)
	}
	if err := q.Order("lower(word)").Find(&out).Error; err != nil {
		return nil, err
	}
	slices.SortStableFunc(out, func(a, b models.Pronunciation) int { return levelRank(pronLevel(a)) - levelRank(pronLevel(b)) })
	return out, nil
}

func emptyNil(p **string) {
	if *p != nil && strings.TrimSpace(**p) == "" {
		*p = nil
	}
}

func (s *Store) SavePronunciation(ctx context.Context, p *models.Pronunciation) error {
	p.Word, p.SayAs = strings.TrimSpace(p.Word), strings.TrimSpace(p.SayAs)
	if p.Word == "" || p.SayAs == "" {
		return fmt.Errorf("%w: enter the word and how to say it", ErrInvalid)
	}
	emptyNil(&p.CustomerID)
	emptyNil(&p.ProjectID)
	emptyNil(&p.GreetingID)
	// An entry belongs to one list only: the narrowest one given.
	switch {
	case p.GreetingID != nil:
		p.ProjectID, p.CustomerID = nil, nil
	case p.ProjectID != nil:
		p.CustomerID = nil
	}
	// One entry per word in each list.
	dup := s.db.WithContext(ctx).Model(&models.Pronunciation{}).Where("lower(word) = lower(?)", p.Word)
	if p.ID != "" {
		dup = dup.Where("id <> ?", p.ID)
	}
	for col, v := range map[string]*string{"customer_id": p.CustomerID, "project_id": p.ProjectID, "greeting_id": p.GreetingID} {
		if v == nil {
			dup = dup.Where(col + " IS NULL")
		} else {
			dup = dup.Where(col+" = ?", *v)
		}
	}
	var n int64
	if err := dup.Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: %q already has a pronunciation in this list", ErrInvalid, p.Word)
	}
	if p.ID == "" {
		p.ID = uuid.NewString()
		return s.db.WithContext(ctx).Create(p).Error
	}
	res := s.db.WithContext(ctx).Model(p).Select("customer_id", "project_id", "greeting_id", "word", "say_as", "match_case", "updated_at").Updates(p)
	if res.Error == nil && res.RowsAffected == 0 {
		return fmt.Errorf("pronunciation %w", ErrNotFound)
	}
	return res.Error
}

func (s *Store) DeletePronunciation(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.Pronunciation{}, "id = ?", id).Error
}

// PronunciationsFor returns the entries that apply within a scope, narrowest first,
// so earlier entries win for the same word.
func (s *Store) PronunciationsFor(ctx context.Context, sc PronScope) ([]models.Pronunciation, error) {
	return s.ListPronunciations(ctx, sc, false)
}

// pronouncer builds the rules for a greeting: its own entries first, then its
// project's, its customer's and the shared ones.
func (s *Store) pronouncer(ctx context.Context, g *models.Greeting) (*script.Pronouncer, error) {
	rows, err := s.ListPronunciations(ctx, PronScope{GreetingID: g.ID, ProjectID: deref(g.ProjectID), CustomerID: deref(g.CustomerID)}, false)
	if err != nil {
		return nil, err
	}
	rules := make([]script.Rule, len(rows))
	for i, r := range rows {
		rules[i] = script.Rule{Word: r.Word, SayAs: r.SayAs, MatchCase: r.MatchCase}
	}
	return script.NewPronouncer(rules), nil
}

// GreetingVariables returns a greeting's saved variable values.
func (s *Store) GreetingVariables(ctx context.Context, id string) (map[string]string, error) {
	g, err := s.getGreeting(ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for k, v := range g.Variables.V {
		out[k] = v
	}
	return out, nil
}

// spokenVariables lists how the voice reads each value the pronunciations change.
func spokenVariables(vars map[string]string, pr *script.Pronouncer) map[string]string {
	out := map[string]string{}
	for k, v := range vars {
		if said := pr.Apply(v); said != v {
			out[k] = said
		}
	}
	return out
}

// copyPronunciations gives a copied greeting or cloned project the entries of
// its source. col is "greeting_id" or "project_id".
func copyPronunciations(tx *gorm.DB, col, from, to string) error {
	var rows []models.Pronunciation
	if err := tx.Where(col+" = ?", from).Find(&rows).Error; err != nil || len(rows) == 0 {
		return err
	}
	for i := range rows {
		rows[i].ID = uuid.NewString()
		if col == "greeting_id" {
			rows[i].GreetingID = &to
		} else {
			rows[i].ProjectID = &to
		}
	}
	return tx.Create(&rows).Error
}
