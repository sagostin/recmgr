package store

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
)

// duckHoldMs keeps a track down through short gaps in the voice, so it
// doesn't pump up between back-to-back blocks.
const duckHoldMs = 250

func (s *Store) layers(db *gorm.DB, greetingID string) ([]models.Layer, error) {
	var out []models.Layer
	err := db.Where("greeting_id = ?", greetingID).Order("track, created_at").Find(&out).Error
	return out, err
}

// placedLayer is a layer resolved against the greeting's layout: where it
// starts and how long it plays, and how it ducks.
type placedLayer struct {
	models.Layer
	Name     string
	StartMs  int
	TrimMs   int // file skipped, including any start before the greeting
	LengthMs int
	SourceMs int // the file's length
	Runs     []run
	PCM      []byte
}

// run is a stretch a layer plays without a split in it, with fades of its own
// and ducking that only hears its own part. A layer no split crosses has one.
type run struct {
	StartMs, LengthMs int
	Envelope          []audio.Point
}

// whole is the layer as if nothing split, faded or ducked it.
func (p placedLayer) whole() audio.Layer {
	return audio.Layer{PCM: p.PCM, StartMs: p.StartMs, TrimStartMs: p.TrimMs, LengthMs: p.LengthMs, Loop: p.Loop, Gain: audio.DbToGain(p.VolumeDb)}
}

func (p placedLayer) mix() []audio.Layer {
	var out []audio.Layer
	for _, r := range p.Runs {
		l := p.whole()
		l.StartMs, l.LengthMs, l.PhaseMs = r.StartMs, r.LengthMs, r.StartMs-p.StartMs
		l.FadeInMs, l.FadeOutMs, l.Envelope = p.FadeInMs, p.FadeOutMs, r.Envelope
		out = append(out, l)
	}
	return out
}

// gainAt is the layer's level at ms in the mix: its ducking and fades, 0–1.
func (p placedLayer) gainAt(ms int) float64 {
	for _, r := range p.Runs {
		in := ms - r.StartMs
		if in < 0 || in >= r.LengthMs {
			continue
		}
		g := audio.GainAt(r.Envelope, float64(ms))
		if p.FadeInMs > 0 && in < p.FadeInMs {
			g *= float64(in) / float64(p.FadeInMs)
		}
		if rest := r.LengthMs - in; p.FadeOutMs > 0 && rest < p.FadeOutMs {
			g *= float64(rest) / float64(p.FadeOutMs)
		}
		return g
	}
	return 0
}

// within keeps the parts of active that fall between from and to.
func within(active []audio.Interval, from, to int) []audio.Interval {
	var out []audio.Interval
	for _, x := range active {
		if x.Start, x.End = max(x.Start, from), min(x.End, to); x.End > x.Start {
			out = append(out, x)
		}
	}
	return out
}

// placeLayers works out where each layer plays in a greeting laid out as
// spans (voice time, before the lead-in), and its ducking, cut at the splits.
// It returns them with the mix's full length and where the splits cut it.
func (s *Store) placeLayers(ctx context.Context, g *models.Greeting, layers []models.Layer, splits []models.Split, blocks []models.Block, spans []audio.Span) ([]placedLayer, int, []int, error) {
	st := g.Settings.V
	lead, tail := max(0, st.LeadInMs), max(0, st.TailMs)
	voiceMs := 0
	blockStart := map[string]int{}
	var voice []audio.Interval
	for _, sp := range spans {
		voiceMs = sp.StartMs + sp.DurMs
		if sp.Piece >= 0 {
			blockStart[blocks[sp.Piece].ID] = lead + sp.StartMs
		}
		if sp.Kind == audio.SpanSpeech && sp.DurMs > 0 {
			voice = append(voice, audio.Interval{Start: lead + sp.StartMs, End: lead + sp.StartMs + sp.DurMs})
		}
	}
	total := lead + voiceMs + tail
	if len(layers) == 0 {
		return nil, total, cutPoints(splitTimes(splits, blocks, spans, lead), total), nil
	}
	names := map[string]string{}
	var files []models.File
	if err := s.db.WithContext(ctx).Omit("data").Where("greeting_id = ?", g.ID).Find(&files).Error; err != nil {
		return nil, 0, nil, err
	}
	for _, f := range files {
		names[f.ID] = f.Name
	}

	var out []placedLayer
	for _, l := range layers {
		pcm, err := s.filePCM(ctx, l.FileID)
		if err != nil {
			return nil, 0, nil, err
		}
		p := placedLayer{Layer: l, Name: names[l.FileID], PCM: pcm, SourceMs: audio.DurationMs(pcm), TrimMs: max(0, l.TrimStartMs)}
		p.StartMs = l.OffsetMs
		if l.AnchorBlockID != nil {
			if at, ok := blockStart[*l.AnchorBlockID]; ok {
				p.StartMs += at
			}
		}
		if p.StartMs < 0 { // starts before the greeting: play from further into the file
			p.TrimMs -= p.StartMs
			p.StartMs = 0
		}
		switch {
		case l.LengthMs > 0:
			p.LengthMs = l.LengthMs
		case l.Loop:
			p.LengthMs = total - p.StartMs
		default:
			p.LengthMs = p.SourceMs - p.TrimMs
		}
		if !l.Loop {
			p.LengthMs = min(p.LengthMs, p.SourceMs-p.TrimMs)
		}
		p.LengthMs = max(0, p.LengthMs)
		out = append(out, p)
	}
	for _, l := range out {
		total = max(total, l.StartMs+l.LengthMs)
	}
	cuts := cutPoints(splitTimes(splits, blocks, spans, lead), total)
	for i := range out {
		l := &out[i]
		end := l.StartMs + l.LengthMs
		from := l.StartMs
		for _, c := range append(slices.Clone(cuts), end) {
			if c = min(c, end); c > from {
				l.Runs = append(l.Runs, run{StartMs: from, LengthMs: c - from})
				from = c
			}
		}
	}
	// Ducking: under the voice, and under the tracks above if asked.
	for i := range out {
		l := &out[i]
		if !l.Duck || l.DuckDb <= 0 {
			continue
		}
		active := append([]audio.Interval(nil), voice...)
		if l.DuckUnder {
			for _, o := range out {
				if o.Track < l.Track && !o.Muted && o.LengthMs > 0 {
					active = append(active, audio.Interval{Start: o.StartMs, End: o.StartMs + o.LengthMs})
				}
			}
		}
		// Voice just past a split doesn't duck the part before it, nor the other way.
		part := 0
		for j := range l.Runs {
			r := &l.Runs[j]
			for part < len(cuts) && cuts[part] <= r.StartMs {
				part++
			}
			from, to := 0, total
			if part > 0 {
				from = cuts[part-1]
			}
			if part < len(cuts) {
				to = cuts[part]
			}
			r.Envelope = audio.DuckEnvelope(within(active, from, to), audio.Duck{Db: l.DuckDb, AttackMs: l.AttackMs, ReleaseMs: l.ReleaseMs, HoldMs: duckHoldMs})
		}
	}
	return out, total, cuts, nil
}

// mixGreeting adds the lead-in and tail around the assembled voice and mixes
// the layers under it.
func mixGreeting(st models.Settings, voice []byte, layers []placedLayer) []byte {
	lead, tail := max(0, st.LeadInMs), max(0, st.TailMs)
	if lead > 0 || tail > 0 {
		voice = append(append(audio.Silence(lead), voice...), audio.Silence(tail)...)
	}
	var mix []audio.Layer
	for _, l := range layers {
		if !l.Muted && l.LengthMs > 0 {
			mix = append(mix, l.mix()...)
		}
	}
	if len(mix) == 0 {
		return voice
	}
	return audio.Mix(voice, mix)
}

// ---- Editing layers ------------------------------------------------------------------

// LayerInput changes a layer; nil fields stay as they are.
type LayerInput struct {
	FileID      string   `json:"file_id"` // when adding
	Track       *int     `json:"track"`
	Anchor      *string  `json:"anchor_block_id"` // "" = the start of the greeting
	OffsetMs    *int     `json:"offset_ms"`
	TrimStartMs *int     `json:"trim_start_ms"`
	LengthMs    *int     `json:"length_ms"`
	Loop        *bool    `json:"loop"`
	VolumeDb    *float64 `json:"volume_db"`
	FadeInMs    *int     `json:"fade_in_ms"`
	FadeOutMs   *int     `json:"fade_out_ms"`
	Duck        *bool    `json:"duck"`
	DuckDb      *float64 `json:"duck_db"`
	AttackMs    *int     `json:"attack_ms"`
	ReleaseMs   *int     `json:"release_ms"`
	DuckUnder   *bool    `json:"duck_under_tracks"`
	Muted       *bool    `json:"muted"`
}

func clampInt(v, lo, hi int) int { return min(max(v, lo), hi) }

func clampF(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Min(math.Max(v, lo), hi)
}

func (in LayerInput) apply(tx *gorm.DB, l *models.Layer) error {
	if in.Anchor != nil {
		if *in.Anchor == "" {
			l.AnchorBlockID = nil
		} else {
			var n int64
			tx.Model(&models.Block{}).Where("id = ? AND greeting_id = ?", *in.Anchor, l.GreetingID).Count(&n)
			if n == 0 {
				return fmt.Errorf("%w: that block isn't in this greeting", ErrInvalid)
			}
			a := *in.Anchor
			l.AnchorBlockID = &a
		}
	}
	const hour = 3600_000
	set := func(dst *int, v *int, lo, hi int) {
		if v != nil {
			*dst = clampInt(*v, lo, hi)
		}
	}
	set(&l.Track, in.Track, 0, 99)
	set(&l.OffsetMs, in.OffsetMs, -hour, hour)
	set(&l.TrimStartMs, in.TrimStartMs, 0, hour)
	set(&l.LengthMs, in.LengthMs, 0, hour)
	set(&l.FadeInMs, in.FadeInMs, 0, 60_000)
	set(&l.FadeOutMs, in.FadeOutMs, 0, 60_000)
	set(&l.AttackMs, in.AttackMs, 1, 5000)
	set(&l.ReleaseMs, in.ReleaseMs, 1, 10_000)
	if in.VolumeDb != nil {
		l.VolumeDb = clampF(*in.VolumeDb, -60, 12)
	}
	if in.DuckDb != nil {
		l.DuckDb = clampF(*in.DuckDb, 0, 60)
	}
	for dst, v := range map[*bool]*bool{&l.Loop: in.Loop, &l.Duck: in.Duck, &l.DuckUnder: in.DuckUnder, &l.Muted: in.Muted} {
		if v != nil {
			*dst = *v
		}
	}
	return nil
}

// createLayer adds a track exactly as given. Create alone would replace a 0 or
// false (no fade, full volume, no ducking) with the column's default.
func createLayer(tx *gorm.DB, l *models.Layer) error {
	want := *l
	if err := tx.Create(l).Error; err != nil {
		return err
	}
	want.CreatedAt, want.UpdatedAt = l.CreatedAt, l.UpdatedAt
	*l = want
	return tx.Model(&models.Layer{}).Where("id = ?", l.ID).Select("*").Updates(l).Error
}

// touch marks the greeting changed, so players fetch the new mix.
func touch(tx *gorm.DB, greetingID, userID string) error {
	return tx.Model(&models.Greeting{}).Where("id = ?", greetingID).Updates(map[string]any{"updated_at": time.Now(), "updated_by": userID}).Error
}

// AddLayer puts one of the greeting's kept files on a new track, from the
// start of the greeting, ducking under the voice. A file shorter than the
// greeting loops.
func (s *Store) AddLayer(ctx context.Context, greetingID string, in LayerInput, userID string) (*models.Layer, error) {
	var l models.Layer
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var f models.File
		if err := tx.Omit("data").First(&f, "id = ? AND greeting_id = ?", in.FileID, greetingID).Error; err != nil {
			return notFound(err, "file")
		}
		existing, err := s.layers(tx, greetingID)
		if err != nil {
			return err
		}
		track := 0
		for _, x := range existing {
			track = max(track, x.Track+1)
		}
		v, err := s.GreetingView(ctx, greetingID)
		if err != nil {
			return err
		}
		l = models.Layer{ID: uuid.NewString(), GreetingID: greetingID, FileID: f.ID, Track: track,
			VolumeDb: -12, FadeInMs: 300, FadeOutMs: 1000, Duck: true, DuckDb: 12, AttackMs: 150, ReleaseMs: 500,
			Loop: f.DurationMs > 0 && f.DurationMs < v.Summary.DurationMs}
		if err := in.apply(tx, &l); err != nil {
			return err
		}
		if err := createLayer(tx, &l); err != nil {
			return err
		}
		if err := touch(tx, greetingID, userID); err != nil {
			return err
		}
		return s.record(tx, &g, models.RevTimeline, "Added the "+shorten(f.Name, 40)+" track", nil, userID)
	})
	return &l, err
}

func (s *Store) UpdateLayer(ctx context.Context, id string, in LayerInput, userID string) (string, error) {
	var l models.Layer
	if err := s.db.WithContext(ctx).First(&l, "id = ?", id).Error; err != nil {
		return "", notFound(err, "track")
	}
	return l.GreetingID, s.editTimeline(ctx, l.GreetingID, userID, func(tx *gorm.DB) (string, error) {
		// Again, now that nobody else can be changing it.
		if err := tx.First(&l, "id = ?", id).Error; err != nil {
			return "", notFound(err, "track")
		}
		before := l
		if err := in.apply(tx, &l); err != nil {
			return "", err
		}
		return "Changed the " + layerName(tx, l) + " track: " + layerChange(before, l), tx.Save(&l).Error
	})
}

func (s *Store) DeleteLayer(ctx context.Context, id, userID string) (string, error) {
	var l models.Layer
	if err := s.db.WithContext(ctx).First(&l, "id = ?", id).Error; err != nil {
		return "", notFound(err, "track")
	}
	return l.GreetingID, s.editTimeline(ctx, l.GreetingID, userID, func(tx *gorm.DB) (string, error) {
		return "Removed the " + layerName(tx, l) + " track", tx.Delete(&l).Error
	})
}

func layerName(tx *gorm.DB, l models.Layer) string {
	var f models.File
	tx.Select("id", "name").First(&f, "id = ?", l.FileID)
	return shorten(f.Name, 40)
}

// layerChange says what differs between two states of a track.
func layerChange(a, b models.Layer) string {
	var out []string
	add := func(changed bool, what string) {
		if changed {
			out = append(out, what)
		}
	}
	add(a.OffsetMs != b.OffsetMs || !sameJSON(a.AnchorBlockID, b.AnchorBlockID), "position")
	add(a.TrimStartMs != b.TrimStartMs || a.LengthMs != b.LengthMs, "length")
	add(a.Track != b.Track, "order")
	add(a.VolumeDb != b.VolumeDb, "volume")
	add(a.Duck != b.Duck || a.DuckDb != b.DuckDb || a.AttackMs != b.AttackMs || a.ReleaseMs != b.ReleaseMs || a.DuckUnder != b.DuckUnder, "ducking")
	add(a.FadeInMs != b.FadeInMs || a.FadeOutMs != b.FadeOutMs, "fades")
	add(a.Loop != b.Loop, "loop")
	add(a.Muted != b.Muted, "mute")
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, ", ")
}

// copyLayers gives a copied greeting the same tracks and splits: files are
// matched by name and blocks by position.
func copyLayers(tx *gorm.DB, fromID, toID string) error {
	var layers []models.Layer
	if err := tx.Where("greeting_id = ?", fromID).Find(&layers).Error; err != nil {
		return err
	}
	var oldFiles, newFiles []models.File
	tx.Omit("data").Where("greeting_id = ?", fromID).Find(&oldFiles)
	tx.Omit("data").Where("greeting_id = ?", toID).Find(&newFiles)
	byName := map[string]string{}
	for _, f := range newFiles {
		byName[f.Name] = f.ID
	}
	fileMap := map[string]string{}
	for _, f := range oldFiles {
		if id, ok := byName[f.Name]; ok {
			fileMap[f.ID] = id
		}
	}
	var oldBlocks, newBlocks []models.Block
	tx.Select("id").Where("greeting_id = ?", fromID).Order("section_index, position").Find(&oldBlocks)
	tx.Select("id").Where("greeting_id = ?", toID).Order("section_index, position").Find(&newBlocks)
	blockMap := map[string]string{}
	for i := range min(len(oldBlocks), len(newBlocks)) {
		blockMap[oldBlocks[i].ID] = newBlocks[i].ID
	}
	for _, l := range layers {
		fid, ok := fileMap[l.FileID]
		if !ok {
			continue
		}
		l.ID, l.GreetingID, l.FileID, l.CreatedAt, l.UpdatedAt = uuid.NewString(), toID, fid, time.Time{}, time.Time{}
		if l.AnchorBlockID != nil {
			if b, ok := blockMap[*l.AnchorBlockID]; ok {
				l.AnchorBlockID = &b
			} else {
				l.AnchorBlockID = nil
			}
		}
		if err := createLayer(tx, &l); err != nil {
			return err
		}
	}
	return copySplits(tx, fromID, toID, blockMap)
}

// layerFileNames lists the kept files a greeting's tracks play.
func layerFileNames(tx *gorm.DB, greetingID string) []string {
	var names []string
	tx.Model(&models.File{}).Where("id IN (SELECT file_id FROM layers WHERE greeting_id = ?)", greetingID).Pluck("name", &names)
	return names
}
