package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
)

// ---- Splits: points that cut the greeting into separate files ------------------------
//
// A split cuts the voice and every track. Each part stands on its own: a track
// fades out into the split and back in after it, and only ducks under what
// plays in the same part. The mix always has the splits in it, so the parts
// are plain slices of what plays on the timeline.

// minPartMs is the shortest part a split may leave.
const minPartMs = 100

// partFadeMs softens the edges of each part's file, so a cut through a sound
// doesn't click.
const partFadeMs = 5

func (s *Store) splits(db *gorm.DB, greetingID string) ([]models.Split, error) {
	var out []models.Split
	err := db.Where("greeting_id = ?", greetingID).Order("created_at, id").Find(&out).Error
	return out, err
}

// splitTimes works out where each split falls in a greeting laid out as spans.
// A split never reaches into the block before the one it is pinned to.
func splitTimes(splits []models.Split, blocks []models.Block, spans []audio.Span, lead int) []int {
	type place struct{ start, end, floor int }
	at := map[string]place{}
	floor := 0
	for _, sp := range spans {
		if sp.Piece < 0 {
			continue
		}
		p := place{start: lead + sp.StartMs, end: lead + sp.StartMs + sp.DurMs, floor: floor}
		at[blocks[sp.Piece].ID] = p
		floor = p.end
	}
	out := make([]int, len(splits))
	for i, x := range splits {
		out[i] = x.OffsetMs
		if x.AnchorBlockID == nil {
			continue
		}
		p, ok := at[*x.AnchorBlockID]
		switch {
		case !ok:
		case x.FromEnd:
			out[i] = p.end + max(0, x.OffsetMs)
		case x.OffsetMs < 0:
			out[i] = max(p.floor, p.start+x.OffsetMs)
		default:
			out[i] = min(p.end, p.start+x.OffsetMs)
		}
	}
	return out
}

// pinSplit is the other way round: what to pin a split at atMs to. Inside a
// block it is measured from the block's start, before one it leads up to it,
// and after the last block it follows that block's end.
func pinSplit(x *models.Split, atMs int, blocks []models.Block, spans []audio.Span, lead int) {
	x.AnchorBlockID, x.OffsetMs, x.FromEnd = nil, atMs, false
	for _, sp := range spans {
		if sp.Piece < 0 {
			continue
		}
		id, start := blocks[sp.Piece].ID, lead+sp.StartMs
		x.AnchorBlockID = &id
		if atMs < start+sp.DurMs {
			x.OffsetMs, x.FromEnd = atMs-start, false
			return
		}
		x.OffsetMs, x.FromEnd = atMs-start-sp.DurMs, true
	}
}

// cutPoints turns split times into the cuts to make in a greeting totalMs
// long: in order, leaving out any that would make too short a part.
func cutPoints(times []int, totalMs int) []int {
	sorted := slices.Clone(times)
	slices.Sort(sorted)
	var out []int
	last := 0
	for _, t := range sorted {
		if t-last >= minPartMs && totalMs-t >= minPartMs {
			out = append(out, t)
			last = t
		}
	}
	return out
}

// Part is one file of a greeting cut at its splits.
type Part struct {
	Name       string `json:"name"` // base filename without extension
	StartMs    int    `json:"start_ms"`
	DurationMs int    `json:"duration_ms"`

	section string
	blocks  []int // the blocks heard in it
}

// partsOf lists the parts between cuts, named after the section each opens with.
func partsOf(cuts []int, totalMs, lead int, blocks []models.Block, spans []audio.Span) []Part {
	out := []Part{}
	start := 0
	for i, end := range append(slices.Clone(cuts), totalMs) {
		p := Part{StartMs: start, DurationMs: end - start}
		name := fmt.Sprintf("part-%d", i+1)
		for _, sp := range spans {
			if sp.Kind != audio.SpanSpeech {
				continue
			}
			a, b := lead+sp.StartMs, lead+sp.StartMs+sp.DurMs
			// A sliver left by a cut near a block's edge doesn't count.
			if min(b, end)-max(a, start) < min(audio.MinCutMs, max(1, sp.DurMs)) {
				continue
			}
			if len(p.blocks) == 0 {
				x := blocks[sp.Piece]
				p.section, name = x.SectionTitle, sectionPart(x.SectionIndex, x.SectionTitle)
			}
			p.blocks = append(p.blocks, sp.Piece)
		}
		p.Name = fmt.Sprintf("%02d-%s", i+1, name)
		out = append(out, p)
		start = end
	}
	return out
}

// ---- Editing splits --------------------------------------------------------------------

var errSplitThere = fmt.Errorf("%w: that's too close to another split or to the end of the greeting", ErrInvalid)

// checkSplit pins x at atMs, refusing places that would leave an empty part.
func (s *Store) checkSplit(ctx context.Context, x *models.Split, atMs int) error {
	a, err := s.arrange(ctx, x.GreetingID)
	if err != nil {
		return err
	}
	times := []int{0, a.total}
	for i, o := range a.splits {
		if o.ID != x.ID {
			times = append(times, a.splitAt[i])
		}
	}
	for _, t := range times {
		if d := t - atMs; d > -minPartMs && d < minPartMs {
			return errSplitThere
		}
	}
	if atMs < 0 || atMs > a.total {
		return errSplitThere
	}
	pinSplit(x, atMs, a.raw, a.spans, a.lead)
	return nil
}

// AddSplit cuts the greeting in two at atMs on its timeline.
func (s *Store) AddSplit(ctx context.Context, greetingID string, atMs int, userID string) error {
	x := models.Split{ID: uuid.NewString(), GreetingID: greetingID}
	if err := s.checkSplit(ctx, &x, atMs); err != nil {
		return err
	}
	return s.editTimeline(ctx, greetingID, userID, func(tx *gorm.DB) (string, error) {
		return "Split into files at " + clockMs(atMs), tx.Create(&x).Error
	})
}

func (s *Store) MoveSplit(ctx context.Context, id string, atMs int, userID string) (string, error) {
	var x models.Split
	if err := s.db.WithContext(ctx).First(&x, "id = ?", id).Error; err != nil {
		return "", notFound(err, "split")
	}
	if err := s.checkSplit(ctx, &x, atMs); err != nil {
		return "", err
	}
	return x.GreetingID, s.editTimeline(ctx, x.GreetingID, userID, func(tx *gorm.DB) (string, error) {
		return "Moved a file split to " + clockMs(atMs),
			tx.Model(&x).Select("anchor_block_id", "offset_ms", "from_end").Updates(&x).Error
	})
}

func (s *Store) DeleteSplit(ctx context.Context, id, userID string) (string, error) {
	var x models.Split
	if err := s.db.WithContext(ctx).First(&x, "id = ?", id).Error; err != nil {
		return "", notFound(err, "split")
	}
	return x.GreetingID, s.editTimeline(ctx, x.GreetingID, userID, func(tx *gorm.DB) (string, error) {
		return "Removed a file split", tx.Delete(&x).Error
	})
}

// editTimeline makes a change that isn't in the script, and notes it in the
// greeting's history. edit says what it did.
func (s *Store) editTimeline(ctx context.Context, greetingID, userID string, edit func(tx *gorm.DB) (string, error)) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		note, err := edit(tx)
		if err != nil {
			return err
		}
		if err := touch(tx, greetingID, userID); err != nil {
			return err
		}
		return s.record(tx, &g, models.RevTimeline, note, nil, userID)
	})
}

// clockMs writes a time as the timeline shows it: 1:04.5.
func clockMs(ms int) string {
	d := (ms + 50) / 100
	return fmt.Sprintf("%d:%02d.%d", d/600, d/10%60, d%10)
}

// ---- Removing blocks -----------------------------------------------------------------

// dropBlocks takes blocks out of the greeting. They are only marked deleted, so
// bringing back an earlier timeline finds their recordings. Recordings still
// waiting to be made are cancelled. Tracks and splits pinned to a dropped block
// are pinned elsewhere. Call it before the remaining blocks are renumbered.
func dropBlocks(tx *gorm.DB, greetingID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var order []string
	if err := tx.Model(&models.Block{}).Where("greeting_id = ?", greetingID).Order("section_index, position").Pluck("id", &order).Error; err != nil {
		return err
	}
	var splits []models.Split
	if err := tx.Where("greeting_id = ? AND anchor_block_id IN ?", greetingID, ids).Find(&splits).Error; err != nil {
		return err
	}
	for _, x := range splits {
		to, ok := repin(x, order, ids)
		if !ok {
			if err := tx.Delete(&x).Error; err != nil {
				return err
			}
			continue
		}
		if err := tx.Model(&to).Select("anchor_block_id", "offset_ms", "from_end").Updates(&to).Error; err != nil {
			return err
		}
	}
	if err := tx.Model(&models.Layer{}).Where("greeting_id = ? AND anchor_block_id IN ?", greetingID, ids).Update("anchor_block_id", nil).Error; err != nil {
		return err
	}
	if err := tx.Where("block_id IN ? AND status = ?", ids, models.TakePending).Delete(&models.Take{}).Error; err != nil {
		return err
	}
	return tx.Delete(&models.Block{}, "id IN ?", ids).Error
}

// repin moves a split off a block that is going away: to the start of the next
// block that stays or, for one after the last block, to the end of the one
// before. It reports false when there is nothing left to split.
func repin(x models.Split, order, dropped []string) (models.Split, bool) {
	i := slices.Index(order, *x.AnchorBlockID)
	if i < 0 {
		return x, false
	}
	step := 1
	if x.FromEnd {
		step = -1
	}
	for j := i + step; j >= 0 && j < len(order); j += step {
		if !slices.Contains(dropped, order[j]) {
			x.AnchorBlockID = &order[j]
			if !x.FromEnd {
				x.OffsetMs = 0
			}
			return x, true
		}
	}
	return x, false
}

// copySplits gives a copied greeting the same splits; blocks maps old block ids to new.
func copySplits(tx *gorm.DB, fromID, toID string, blocks map[string]string) error {
	var splits []models.Split
	if err := tx.Where("greeting_id = ?", fromID).Order("created_at, id").Find(&splits).Error; err != nil {
		return err
	}
	for _, x := range splits {
		if x.AnchorBlockID != nil {
			b, ok := blocks[*x.AnchorBlockID]
			if !ok {
				continue
			}
			x.AnchorBlockID = &b
		}
		x.ID, x.GreetingID, x.CreatedAt = uuid.NewString(), toID, time.Time{}
		if err := tx.Create(&x).Error; err != nil {
			return err
		}
	}
	return nil
}

// ---- The timeline in the history ---------------------------------------------------------

// timelineState reads what a revision keeps of the timeline.
func timelineState(tx *gorm.DB, greetingID string) (*models.TimelineState, error) {
	st := &models.TimelineState{Blocks: []models.BlockState{}, Layers: []models.LayerState{}, Splits: []models.Split{}}
	var blocks []models.Block
	if err := tx.Select("id", "current_take_id", "trim_start_ms", "trim_end_ms").Where("greeting_id = ?", greetingID).Order("section_index, position").Find(&blocks).Error; err != nil {
		return nil, err
	}
	for _, b := range blocks {
		st.Blocks = append(st.Blocks, models.BlockState{ID: b.ID, TakeID: b.CurrentTakeID, TrimStartMs: b.TrimStartMs, TrimEndMs: b.TrimEndMs})
	}
	var layers []models.Layer
	if err := tx.Where("greeting_id = ?", greetingID).Order("track, created_at").Find(&layers).Error; err != nil {
		return nil, err
	}
	if len(layers) > 0 {
		var files []models.File
		if err := tx.Select("id", "name").Where("greeting_id = ?", greetingID).Find(&files).Error; err != nil {
			return nil, err
		}
		names := map[string]string{}
		for _, f := range files {
			names[f.ID] = f.Name
		}
		for _, l := range layers {
			st.Layers = append(st.Layers, models.LayerState{Layer: l, Name: names[l.FileID]})
		}
	}
	err := tx.Where("greeting_id = ?", greetingID).Order("created_at, id").Find(&st.Splits).Error
	return st, err
}

// plainTimeline strips a state down to what counts as a change to it: not the
// rows' ids and times, nor (unless takes is set) which recording is in use,
// which changes on its own when one finishes.
func plainTimeline(st *models.TimelineState, takes bool) *models.TimelineState {
	if st == nil {
		return nil
	}
	out := &models.TimelineState{Blocks: []models.BlockState{}, Layers: []models.LayerState{}, Splits: []models.Split{}}
	for _, b := range st.Blocks {
		if !takes {
			b.TakeID = nil
		}
		out.Blocks = append(out.Blocks, b)
	}
	for _, l := range st.Layers {
		l.ID, l.CreatedAt, l.UpdatedAt = "", time.Time{}, time.Time{}
		out.Layers = append(out.Layers, l)
	}
	for _, x := range st.Splits {
		x.ID, x.CreatedAt = "", time.Time{}
		out.Splits = append(out.Splits, x)
	}
	return out
}

// syncTimeline brings the latest revision's timeline up to date after a change
// that makes no revision of its own, such as a recording finishing. That way a
// revision holds the timeline as it was just before the next change.
func syncTimeline(tx *gorm.DB, greetingID string) error {
	last, err := lastRevision(tx, greetingID, 0)
	if err != nil || last.ID == "" {
		return err
	}
	st, err := timelineState(tx, greetingID)
	if err != nil {
		return err
	}
	// UpdateColumn keeps updated_at, which decides whether later edits fold in.
	return tx.Model(&last).UpdateColumn("timeline", models.JSONB[*models.TimelineState]{V: st}).Error
}

// syncBlockTimeline is syncTimeline for the greeting a block is in, taking the
// greeting's lock first, as every other edit does.
func syncBlockTimeline(tx *gorm.DB, blockID string, change func() error) error {
	var b models.Block
	if err := tx.Unscoped().Select("id", "greeting_id").First(&b, "id = ?", blockID).Error; err != nil {
		return notFound(err, "block")
	}
	var g models.Greeting
	if err := tx.Clauses(forUpdate).Select("id").First(&g, "id = ?", b.GreetingID).Error; err != nil {
		return notFound(err, "greeting")
	}
	if err := change(); err != nil {
		return err
	}
	return syncTimeline(tx, b.GreetingID)
}

// BackfillTimelines gives greetings from before the history kept timelines a
// starting point to roll back to.
func (s *Store) BackfillTimelines(ctx context.Context) error {
	var ids []string
	if err := s.db.WithContext(ctx).Raw(`SELECT r.greeting_id FROM revisions r WHERE r.timeline = 'null'::jsonb
		AND r.number = (SELECT max(number) FROM revisions x WHERE x.greeting_id = r.greeting_id)`).Scan(&ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var g models.Greeting
			err := tx.Clauses(forUpdate).Select("id").First(&g, "id = ?", id).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			return syncTimeline(tx, id)
		}); err != nil {
			return err
		}
	}
	return nil
}

// layoutSettings are the settings that shape the timeline rather than the voice.
func layoutSettings(to *models.Settings, from models.Settings) {
	to.GapMs, to.TrimSilence, to.LeadInMs, to.TailMs = from.GapMs, from.TrimSilence, from.LeadInMs, from.TailMs
}

// RestoreTimeline puts everything on the timeline back as a revision had it:
// the script, each block's recording and cuts, the tracks, the splits, and the
// gaps and time around the voice. Voice and delivery settings stay as they are.
func (s *Store) RestoreTimeline(ctx context.Context, greetingID, revisionID string, baseVersion *int, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var rev models.Revision
		if err := tx.First(&rev, "id = ? AND greeting_id = ?", revisionID, greetingID).Error; err != nil {
			return notFound(err, "version")
		}
		want := rev.Timeline.V
		if want == nil {
			return fmt.Errorf("%w: version %d is from before timelines were kept; restore its script instead", ErrInvalid, rev.Number)
		}
		if baseVersion != nil && *baseVersion != g.Version {
			return &ConflictError{Version: g.Version, UpdatedByName: nameOf(s.userNames(ctx), g.UpdatedBy)}
		}
		now, err := timelineState(tx, greetingID)
		if err != nil {
			return err
		}
		settings := g.Settings.V
		layoutSettings(&settings, rev.Settings.V)
		if rev.Script == g.Script && settings == g.Settings.V && sameJSON(plainTimeline(want, true), plainTimeline(now, true)) {
			return fmt.Errorf("%w: the timeline already matches version %d", ErrInvalid, rev.Number)
		}

		ids := make([]string, len(want.Blocks))
		for i, b := range want.Blocks {
			ids[i] = b.ID
		}
		blockIDs, err := s.restoreBlocks(tx, &g, rev, ids, userID)
		if err != nil {
			return err
		}
		if err := restoreTakes(tx, want.Blocks, blockIDs); err != nil {
			return err
		}
		anchor := func(id *string) *string {
			if id != nil {
				if to, ok := blockIDs[*id]; ok {
					return &to
				}
			}
			return nil
		}

		// Tracks, leaving out any whose file has been deleted since.
		var files []string
		if err := tx.Model(&models.File{}).Where("greeting_id = ?", greetingID).Pluck("id", &files).Error; err != nil {
			return err
		}
		if err := tx.Where("greeting_id = ?", greetingID).Delete(&models.Layer{}).Error; err != nil {
			return err
		}
		var lost []string
		for _, l := range want.Layers {
			if !slices.Contains(files, l.FileID) {
				lost = append(lost, l.Name)
				continue
			}
			row := l.Layer
			row.GreetingID, row.AnchorBlockID = greetingID, anchor(l.AnchorBlockID)
			if err := createLayer(tx, &row); err != nil {
				return err
			}
		}
		if err := tx.Where("greeting_id = ?", greetingID).Delete(&models.Split{}).Error; err != nil {
			return err
		}
		for _, x := range want.Splits {
			had := x.AnchorBlockID != nil
			x.GreetingID, x.AnchorBlockID = greetingID, anchor(x.AnchorBlockID)
			if had && x.AnchorBlockID == nil {
				continue
			}
			if err := tx.Create(&x).Error; err != nil {
				return err
			}
		}

		g.Settings.V = settings
		if err := tx.Model(&models.Greeting{}).Where("id = ?", greetingID).Update("settings", g.Settings).Error; err != nil {
			return err
		}
		if err := touch(tx, greetingID, userID); err != nil {
			return err
		}
		note := fmt.Sprintf("Restored the timeline from version %d", rev.Number)
		if len(lost) > 0 {
			note += fmt.Sprintf(", without %s: the audio has been deleted", strings.Join(lost, ", "))
		}
		return s.record(tx, &g, models.RevRestore, note, nil, userID)
	})
}

// restoreBlocks makes the greeting's blocks those of rev's script, using the
// blocks named by ids, removed ones included. It returns the id each has now.
func (s *Store) restoreBlocks(tx *gorm.DB, g *models.Greeting, rev models.Revision, ids []string, userID string) (map[string]string, error) {
	secs := parsedSections(rev.Script)
	var flat []*models.Block
	for _, sec := range secs {
		flat = append(flat, sec.Blocks...)
	}
	out := map[string]string{}
	if len(flat) != len(ids) {
		// Not a state this script can hold; match blocks by their text instead.
		if err := s.saveScript(tx, g, rev.Script, rev.Script != g.Script, userID); err != nil {
			return nil, err
		}
		for _, id := range ids {
			out[id] = id
		}
		return out, keepLive(tx, g.ID, out)
	}
	var have []string
	if len(ids) > 0 {
		q := tx.Unscoped().Model(&models.Block{}).Where("greeting_id = ? AND id IN ?", g.ID, ids)
		if err := q.Pluck("id", &have).Error; err != nil {
			return nil, err
		}
		if err := tx.Unscoped().Model(&models.Block{}).Where("greeting_id = ? AND id IN ?", g.ID, ids).Update("deleted_at", nil).Error; err != nil {
			return nil, err
		}
	}
	for i, id := range ids {
		if slices.Contains(have, id) {
			flat[i].ID = id
		}
	}
	if err := s.storeSections(tx, g, secs, rev.Script, rev.Script != g.Script, userID); err != nil {
		return nil, err
	}
	for i, id := range ids {
		out[id] = flat[i].ID
	}
	return out, nil
}

// keepLive drops the entries of ids whose block isn't in the greeting now.
func keepLive(tx *gorm.DB, greetingID string, ids map[string]string) error {
	var live []string
	if err := tx.Model(&models.Block{}).Where("greeting_id = ?", greetingID).Pluck("id", &live).Error; err != nil {
		return err
	}
	for from, to := range ids {
		if !slices.Contains(live, to) {
			delete(ids, from)
		}
	}
	return nil
}

// restoreTakes puts back each block's recording and cuts. A block whose
// recording has been deleted since keeps the one it has, uncut.
func restoreTakes(tx *gorm.DB, blocks []models.BlockState, ids map[string]string) error {
	for _, b := range blocks {
		id, ok := ids[b.ID]
		if !ok {
			continue
		}
		fields := map[string]any{"trim_start_ms": b.TrimStartMs, "trim_end_ms": b.TrimEndMs}
		if b.TakeID == nil {
			fields["current_take_id"] = nil
		} else {
			var n int64
			if err := tx.Model(&models.Take{}).Where("id = ? AND block_id = ? AND status = ?", *b.TakeID, id, models.TakeReady).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				fields["current_take_id"] = *b.TakeID
			} else {
				fields["trim_start_ms"], fields["trim_end_ms"] = 0, 0
			}
		}
		if err := tx.Model(&models.Block{}).Where("id = ?", id).Updates(fields).Error; err != nil {
			return err
		}
	}
	return nil
}
