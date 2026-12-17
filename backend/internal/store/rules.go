package store

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"recording-manager/internal/models"
)

func (s *Store) ListWritingRules(ctx context.Context) ([]models.WritingRule, error) {
	out := []models.WritingRule{}
	err := s.db.WithContext(ctx).Order("created_at").Find(&out).Error
	return out, err
}

func (s *Store) SaveWritingRule(ctx context.Context, r *models.WritingRule) error {
	r.Instruction = strings.TrimSpace(r.Instruction)
	if r.Instruction == "" {
		return fmt.Errorf("%w: write the rule", ErrInvalid)
	}
	if r.Providers.V == nil {
		r.Providers.V = []string{}
	}
	if r.ID == "" {
		r.ID = uuid.NewString()
		// gorm skips zero values that have a default, so a new disabled rule needs it set after create.
		enabled := r.Enabled
		if err := s.db.WithContext(ctx).Create(r).Error; err != nil {
			return err
		}
		if !enabled {
			r.Enabled = false
			return s.db.WithContext(ctx).Model(r).Update("enabled", false).Error
		}
		return nil
	}
	res := s.db.WithContext(ctx).Model(r).Select("instruction", "providers", "enabled", "updated_at").Updates(r)
	if res.Error == nil && res.RowsAffected == 0 {
		return fmt.Errorf("writing rule %w", ErrNotFound)
	}
	return res.Error
}

func (s *Store) DeleteWritingRule(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.WritingRule{}, "id = ?", id).Error
}

// WritingRulesFor returns the enabled rules for drafts read by ttsProvider: the shared
// rules, plus those tagged with that provider. With no provider, only shared rules.
func (s *Store) WritingRulesFor(ctx context.Context, ttsProvider string) ([]string, error) {
	rules, err := s.ListWritingRules(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rules {
		if r.Enabled && (len(r.Providers.V) == 0 || slices.Contains(r.Providers.V, ttsProvider)) {
			out = append(out, r.Instruction)
		}
	}
	return out, nil
}
