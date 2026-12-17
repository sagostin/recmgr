package store

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"strings"
)

const (
	maxTags   = 12
	maxTagLen = 32
)

// NormalizeTags lower-cases, hyphenates, trims and de-duplicates tags.
func NormalizeTags(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range in {
		t = strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t, "#")))), "-")
		t = strings.Trim(t, "-,")
		if len(t) > maxTagLen {
			t = t[:maxTagLen]
		}
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) == maxTags {
			break
		}
	}
	return out
}

// TagFromType turns a greeting type id (after_hours) into its tag (after-hours).
func TagFromType(t string) string { return strings.ReplaceAll(t, "_", "-") }

// tagList scans a jsonb array in raw Scan queries.
type tagList []string

func (t *tagList) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case nil:
		*t = tagList{}
		return nil
	case []byte:
		b = v
	case string:
		b = []byte(v)
	}
	return json.Unmarshal(b, (*[]string)(t))
}

func (t tagList) Value() (driver.Value, error) {
	b, err := json.Marshal([]string(t))
	return string(b), err
}

type TagCount struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// Tags lists tags in use with how many greetings carry each, optionally for one customer.
func (s *Store) Tags(ctx context.Context, customerID string) ([]TagCount, error) {
	q := s.db.WithContext(ctx).Table("greetings g, jsonb_array_elements_text(g.tags) AS t(tag)").
		Select("t.tag AS tag, count(*) AS count").Group("t.tag").Order("count DESC, t.tag")
	if customerID != "" {
		q = q.Where("g.customer_id = ?", customerID)
	}
	out := []TagCount{}
	return out, q.Scan(&out).Error
}
