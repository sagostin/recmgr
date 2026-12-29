package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
)

// Saves by the same person within mergeWindow of each other fold into one
// revision, up to mergeSpan in total, so autosave doesn't flood the history.
const (
	mergeWindow = 10 * time.Minute
	mergeSpan   = time.Hour
	maxLabel    = 80
	maxGenTexts = 40
)

func snapshot(g *models.Greeting) models.Revision {
	r := models.Revision{
		GreetingID: g.ID, Name: g.Name, Script: g.Script, Provider: g.Provider, Voice: g.Voice,
		Settings: g.Settings, Variables: g.Variables, Tags: g.Tags,
	}
	if r.Variables.V == nil {
		r.Variables.V = map[string]string{}
	}
	if r.Tags.V == nil {
		r.Tags.V = []string{}
	}
	r.Generated.V = []string{}
	return r
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// sameContent reports whether two revisions hold the same greeting state,
// whichever recordings were in use.
func sameContent(a, b *models.Revision) bool {
	return a.Name == b.Name && a.Script == b.Script && a.Provider == b.Provider && a.Voice == b.Voice &&
		sameJSON(a.Settings.V, b.Settings.V) && sameJSON(a.Variables.V, b.Variables.V) && sameJSON(a.Tags.V, b.Tags.V) &&
		sameJSON(plainTimeline(a.Timeline.V, false), plainTimeline(b.Timeline.V, false))
}

func lastRevision(tx *gorm.DB, greetingID string, before int) (models.Revision, error) {
	var r models.Revision
	q := tx.Where("greeting_id = ?", greetingID)
	if before > 0 {
		q = q.Where("number < ?", before)
	}
	err := q.Order("number DESC").Limit(1).Find(&r).Error
	return r, err
}

// record notes the greeting's current state in its history. The caller holds the
// greeting row lock, which also keeps revision numbers in order.
//
//   - edit: skipped when nothing changed; folded into the previous edit by the
//     same person if it was recent and unnamed; dropped if the edits undid it.
//   - timeline: the same, but only folded into the last one when it is the same
//     change again (note says which), so each step can be rolled back to.
//   - generate: a checkpoint of what was recorded; repeat generations of the
//     same text by the same person fold together.
func (s *Store) record(tx *gorm.DB, g *models.Greeting, kind, note string, generated []string, userID string) error {
	snap := snapshot(g)
	snap.Kind, snap.Note, snap.CreatedBy = kind, note, &userID
	state, err := timelineState(tx, g.ID)
	if err != nil {
		return err
	}
	snap.Timeline.V = state
	editing := kind == models.RevEdit || kind == models.RevTimeline
	if kind == models.RevGenerate {
		snap.Takes = len(generated)
		snap.Generated.V = capTexts(generated)
	}
	last, err := lastRevision(tx, g.ID, 0)
	if err != nil {
		return err
	}
	now := time.Now()
	if last.ID != "" {
		if editing && sameContent(&last, &snap) {
			return syncTimeline(tx, g.ID)
		}
		mine := last.CreatedBy != nil && *last.CreatedBy == userID
		recent := now.Sub(last.UpdatedAt) < mergeWindow && now.Sub(last.CreatedAt) < mergeSpan
		if last.Kind == kind && mine && recent && last.Label == "" && (editing || (kind == models.RevGenerate && sameContent(&last, &snap))) {
			prev, err := lastRevision(tx, g.ID, last.Number)
			if err != nil {
				return err
			}
			if editing && prev.ID != "" && sameContent(&prev, &snap) {
				// The edits since prev were all undone.
				if err := tx.Delete(&last).Error; err != nil {
					return err
				}
				return syncTimeline(tx, g.ID)
			}
			if kind == models.RevTimeline && last.Note != note {
				return s.addRevision(tx, &snap, &last)
			}
			fields := map[string]any{"updated_at": now, "timeline": snap.Timeline}
			if editing {
				fields["saves"] = last.Saves + 1
				fields["name"], fields["script"], fields["provider"], fields["voice"] = snap.Name, snap.Script, snap.Provider, snap.Voice
				fields["settings"], fields["variables"], fields["tags"] = snap.Settings, snap.Variables, snap.Tags
				fields["added"], fields["removed"] = diffStats(prev.Script, snap.Script)
			} else {
				fields["takes"] = last.Takes + snap.Takes
				fields["generated"] = models.JSONB[[]string]{V: capTexts(append(last.Generated.V, generated...))}
				if note != "" && !strings.Contains(last.Note, note) {
					fields["note"] = strings.TrimPrefix(last.Note+", "+note, ", ")
				}
			}
			return tx.Model(&last).Updates(fields).Error
		}
	}
	return s.addRevision(tx, &snap, &last)
}

func (s *Store) addRevision(tx *gorm.DB, snap, last *models.Revision) error {
	snap.ID = uuid.NewString()
	snap.Number = last.Number + 1
	snap.Saves = 1
	snap.Added, snap.Removed = diffStats(last.Script, snap.Script)
	return tx.Create(snap).Error
}

func capTexts(t []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, x := range t {
		if x = strings.TrimSpace(x); x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	if len(out) > maxGenTexts {
		out = out[len(out)-maxGenTexts:]
	}
	return out
}

func (s *Store) ListRevisions(ctx context.Context, greetingID string) ([]models.Revision, error) {
	if _, err := s.getGreeting(ctx, greetingID); err != nil {
		return nil, err
	}
	var out []models.Revision
	if err := s.db.WithContext(ctx).Where("greeting_id = ?", greetingID).Order("number DESC").Limit(1000).Find(&out).Error; err != nil {
		return nil, err
	}
	names := s.userNames(ctx)
	for i := range out {
		out[i].CreatedByName = nameOf(names, out[i].CreatedBy)
	}
	return out, nil
}

// RestoreRevision puts an earlier revision's script back. Voice and settings stay
// as they are; the history shows how they differed.
func (s *Store) RestoreRevision(ctx context.Context, greetingID, revisionID string, baseVersion *int, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var rev models.Revision
		if err := tx.First(&rev, "id = ? AND greeting_id = ?", revisionID, greetingID).Error; err != nil {
			return notFound(err, "version")
		}
		if rev.Script == g.Script {
			return fmt.Errorf("%w: the script already matches version %d", ErrInvalid, rev.Number)
		}
		if baseVersion != nil && *baseVersion != g.Version {
			return &ConflictError{Version: g.Version, UpdatedByName: nameOf(s.userNames(ctx), g.UpdatedBy)}
		}
		if err := s.saveScript(tx, &g, rev.Script, true, userID); err != nil {
			return err
		}
		return s.record(tx, &g, models.RevRestore, fmt.Sprintf("Restored version %d", rev.Number), nil, userID)
	})
}

// LabelRevision names a revision ("Sent to client"); an empty label clears it.
func (s *Store) LabelRevision(ctx context.Context, greetingID, revisionID, label string) (models.Revision, error) {
	label = strings.TrimSpace(label)
	if len([]rune(label)) > maxLabel {
		return models.Revision{}, fmt.Errorf("%w: keep the name under %d characters", ErrInvalid, maxLabel)
	}
	var rev models.Revision
	db := s.db.WithContext(ctx)
	if err := db.First(&rev, "id = ? AND greeting_id = ?", revisionID, greetingID).Error; err != nil {
		return rev, notFound(err, "version")
	}
	// UpdateColumn keeps updated_at, which decides whether later edits fold in.
	if err := db.Model(&rev).UpdateColumn("label", label).Error; err != nil {
		return rev, err
	}
	rev.Label = label
	return rev, nil
}

// diffStats counts script lines added and removed between two texts (LCS).
func diffStats(a, b string) (added, removed int) {
	if a == b {
		return 0, 0
	}
	al, bl := splitLines(a), splitLines(b)
	// Trim the common head and tail; edits are usually local.
	for len(al) > 0 && len(bl) > 0 && al[0] == bl[0] {
		al, bl = al[1:], bl[1:]
	}
	for len(al) > 0 && len(bl) > 0 && al[len(al)-1] == bl[len(bl)-1] {
		al, bl = al[:len(al)-1], bl[:len(bl)-1]
	}
	n, m := len(al), len(bl)
	if n == 0 || m == 0 || n*m > 4_000_000 {
		return m, n
	}
	prev := make([]int, m+1)
	cur := make([]int, m+1)
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if al[i-1] == bl[j-1] {
				cur[j] = prev[j-1] + 1
			} else {
				cur[j] = max(prev[j], cur[j-1])
			}
		}
		prev, cur = cur, prev
	}
	common := prev[m]
	return m - common, n - common
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimRight(s, "\n"), "\n")
}
