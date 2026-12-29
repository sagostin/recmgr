package store

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// ---- Clips: kept audio files placed in a greeting with [audio: name] ----------------

// Decoder turns any audio file ffmpeg reads into internal PCM. Set by main;
// without one, clips can't be played.
type Decoder func(ctx context.Context, data []byte) ([]byte, error)

func (s *Store) SetDecoder(d Decoder) { s.decode = d }

// audible reports whether a block plays audio (and so gets gaps around it).
func audible(kind string) bool { return kind == script.KindSpeech || kind == script.KindClip }

// clipFiles maps a greeting's kept files by the name a clip uses. When two
// files share a name, the older one wins.
func (s *Store) clipFiles(db *gorm.DB, greetingID string) (map[string]models.File, error) {
	var files []models.File
	if err := db.Omit("data").Where("greeting_id = ?", greetingID).Order("created_at").Find(&files).Error; err != nil {
		return nil, err
	}
	out := map[string]models.File{}
	for _, f := range files {
		name := script.ClipName(f.Name)
		if _, ok := out[name]; !ok {
			out[name] = f
		}
	}
	return out, nil
}

// filePCM returns a kept file as PCM, decoding it the first time.
func (s *Store) filePCM(ctx context.Context, fileID string) ([]byte, error) {
	var fa models.FileAudio
	err := s.db.WithContext(ctx).First(&fa, "file_id = ?", fileID).Error
	if err == nil {
		return fa.PCM, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if s.decode == nil {
		return nil, fmt.Errorf("%w: audio clips can't be decoded here", ErrInvalid)
	}
	var f models.File
	if err := s.db.WithContext(ctx).First(&f, "id = ?", fileID).Error; err != nil {
		return nil, notFound(err, "file")
	}
	pcm, err := s.decode(ctx, f.Data)
	if err != nil {
		return nil, fmt.Errorf("%w: could not read %s: %v", ErrInvalid, f.Name, err)
	}
	// Another request may have decoded it meanwhile; either copy is the same.
	s.db.WithContext(ctx).Exec(`INSERT INTO file_audio (file_id, pcm) VALUES (?, ?) ON CONFLICT DO NOTHING`, fileID, pcm)
	return pcm, nil
}

// blockAudio loads the audio each block plays: a speech block's current take
// or a clip's file, uncut. Blocks that have none are listed in missing.
func (s *Store) blockAudio(ctx context.Context, greetingID string, blocks []models.Block) (map[string][]byte, []string, error) {
	var takeIDs, missing []string
	hasClip := false
	for _, b := range blocks {
		switch {
		case b.Kind == script.KindSpeech && b.CurrentTakeID != nil:
			takeIDs = append(takeIDs, *b.CurrentTakeID)
		case b.Kind == script.KindSpeech:
			missing = append(missing, b.ID)
		case b.Kind == script.KindClip:
			hasClip = true
		}
	}
	out := map[string][]byte{}
	if len(takeIDs) > 0 {
		var audios []models.TakeAudio
		if err := s.db.WithContext(ctx).Where("take_id IN ?", takeIDs).Find(&audios).Error; err != nil {
			return nil, nil, err
		}
		byTake := map[string][]byte{}
		for _, a := range audios {
			byTake[a.TakeID] = a.PCM
		}
		for _, b := range blocks {
			if b.Kind == script.KindSpeech && b.CurrentTakeID != nil {
				out[b.ID] = byTake[*b.CurrentTakeID]
			}
		}
	}
	if hasClip {
		files, err := s.clipFiles(s.db.WithContext(ctx), greetingID)
		if err != nil {
			return nil, nil, err
		}
		for _, b := range blocks {
			if b.Kind != script.KindClip {
				continue
			}
			f, ok := files[b.Text]
			if !ok {
				missing = append(missing, b.ID)
				continue
			}
			pcm, err := s.filePCM(ctx, f.ID)
			if err != nil {
				return nil, nil, err
			}
			out[b.ID] = pcm
		}
	}
	return out, missing, nil
}

// piece is how a block goes into the assembled greeting.
func piece(b models.Block, pcm []byte) audio.Piece {
	if b.Kind == script.KindPause {
		return audio.Piece{Pause: true, PauseMs: b.PauseMs}
	}
	return audio.Piece{PCM: pcm, Raw: b.Kind == script.KindClip, CutStartMs: b.TrimStartMs, CutEndMs: b.TrimEndMs}
}

// cutLength is what is left of sourceMs once a block's cuts are taken off.
func cutLength(sourceMs int, b models.Block) int {
	if sourceMs <= 0 {
		return 0
	}
	keep := min(sourceMs, audio.MinCutMs)
	return max(keep, sourceMs-max(0, b.TrimStartMs)-max(0, b.TrimEndMs))
}

// uniqueFileName makes a kept file's name usable as a clip name and unlike the
// greeting's other files: "Chime.mp3", then "Chime (2).mp3".
func (s *Store) uniqueFileName(db *gorm.DB, greetingID, name string) (string, error) {
	name = script.ClipName(name)
	if name == "" {
		name = "audio"
	}
	var taken []string
	if err := db.Model(&models.File{}).Where("greeting_id = ?", greetingID).Pluck("name", &taken).Error; err != nil {
		return "", err
	}
	used := map[string]bool{}
	for _, n := range taken {
		used[script.ClipName(n)] = true
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 2; used[name]; i++ {
		name = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
	return name, nil
}

// ---- Rewriting a greeting from its blocks -----------------------------------------

// blockSection is a section as the block operations see it: blocks in order,
// existing ones by identity, new ones with an empty ID.
type blockSection struct {
	Title  string
	Blocks []*models.Block
}

// loadSections reads a greeting's blocks grouped into sections. Section titles
// come from the script, so a section with no blocks left keeps its heading.
func loadSections(tx *gorm.DB, g *models.Greeting) ([]blockSection, error) {
	var blocks []models.Block
	if err := tx.Where("greeting_id = ?", g.ID).Order("section_index, position").Find(&blocks).Error; err != nil {
		return nil, err
	}
	var secs []blockSection
	for _, s := range script.Parse(g.Script) {
		secs = append(secs, blockSection{Title: s.Title})
	}
	for i := range blocks {
		b := &blocks[i]
		for len(secs) <= b.SectionIndex {
			secs = append(secs, blockSection{Title: b.SectionTitle})
		}
		secs[b.SectionIndex].Blocks = append(secs[b.SectionIndex].Blocks, b)
	}
	return secs, nil
}

// parsedSections is a script's sections as new blocks.
func parsedSections(src string) []blockSection {
	var secs []blockSection
	for _, sec := range script.Parse(src) {
		x := blockSection{Title: sec.Title}
		for _, b := range sec.Blocks {
			x.Blocks = append(x.Blocks, &models.Block{Kind: b.Kind, Text: b.Text, PauseMs: b.PauseMs, Provider: b.Provider, Voice: b.Voice, Speed: b.Speed, Style: b.Style})
		}
		secs = append(secs, x)
	}
	return secs
}

func scriptBlock(b *models.Block) script.Block {
	return script.Block{Kind: b.Kind, Text: b.Text, PauseMs: b.PauseMs, Provider: b.Provider, Voice: b.Voice, Speed: b.Speed, Style: b.Style}
}

// writeSections stores secs as the greeting's blocks and script. Unlike
// saveScript it keeps every block's identity (and so its recordings and cuts)
// however blocks were moved, copied or split. It reports whether the script changed.
func (s *Store) writeSections(tx *gorm.DB, g *models.Greeting, secs []blockSection, userID string) (bool, error) {
	// An untitled first section with nothing in it leaves no trace in the script.
	if len(secs) > 0 && secs[0].Title == "" && len(secs[0].Blocks) == 0 {
		secs = secs[1:]
	}
	var ss []script.Section
	for _, sec := range secs {
		x := script.Section{Title: sec.Title, Blocks: []script.Block{}}
		for _, b := range sec.Blocks {
			x.Blocks = append(x.Blocks, scriptBlock(b))
		}
		ss = append(ss, x)
	}
	src := script.Serialize(ss)
	if len(ss) == 0 {
		src = ""
	}
	changed := src != g.Script

	// The script must read back as exactly these blocks; if some text would
	// parse differently, fall back to matching blocks by content.
	parsed := script.Parse(src)
	same := len(parsed) == len(ss)
	for i := 0; same && i < len(ss); i++ {
		same = len(parsed[i].Blocks) == len(ss[i].Blocks)
		for j := 0; same && j < len(ss[i].Blocks); j++ {
			same = parsed[i].Blocks[j].Kind == ss[i].Blocks[j].Kind && parsed[i].Blocks[j].Text == ss[i].Blocks[j].Text
		}
	}
	if !same {
		return changed, s.saveScript(tx, g, src, changed, userID)
	}
	return changed, s.storeSections(tx, g, secs, src, changed, userID)
}

// storeSections makes secs the greeting's blocks and src, which must parse to
// them, its script. Blocks not in secs are dropped.
func (s *Store) storeSections(tx *gorm.DB, g *models.Greeting, secs []blockSection, src string, changed bool, userID string) error {
	keep := map[string]bool{}
	for _, sec := range secs {
		for _, b := range sec.Blocks {
			keep[b.ID] = true
		}
	}
	var drop []string
	if err := tx.Model(&models.Block{}).Where("greeting_id = ?", g.ID).Pluck("id", &drop).Error; err != nil {
		return err
	}
	drop = slices.DeleteFunc(drop, func(id string) bool { return keep[id] })
	if err := dropBlocks(tx, g.ID, drop); err != nil {
		return err
	}
	for si, sec := range secs {
		for pi, b := range sec.Blocks {
			b.GreetingID, b.SectionIndex, b.SectionTitle, b.Position = g.ID, si, sec.Title, pi
			if b.ID == "" {
				b.ID = uuid.NewString()
				if err := tx.Create(b).Error; err != nil {
					return err
				}
			} else if err := tx.Model(&models.Block{}).Where("id = ?", b.ID).Updates(map[string]any{
				"section_index": si, "section_title": sec.Title, "position": pi, "kind": b.Kind, "text": b.Text,
				"pause_ms": b.PauseMs, "provider": b.Provider, "voice": b.Voice, "speed": b.Speed, "style": b.Style,
				"trim_start_ms": b.TrimStartMs, "trim_end_ms": b.TrimEndMs,
			}).Error; err != nil {
				return err
			}
		}
	}
	fields := map[string]any{"script": src, "updated_at": time.Now(), "updated_by": userID}
	if changed {
		fields["version"] = gorm.Expr("version + 1")
	}
	if err := tx.Model(&models.Greeting{}).Where("id = ?", g.ID).Updates(fields).Error; err != nil {
		return err
	}
	g.Script, g.UpdatedBy = src, &userID
	if changed {
		g.Version++
	}
	return nil
}

// blockName is how the history refers to a block.
func blockName(b *models.Block) string {
	switch b.Kind {
	case script.KindPause:
		return "the " + script.FormatDuration(b.PauseMs) + " pause"
	case script.KindClip:
		return "the clip " + shorten(b.Text, 40)
	}
	return "“" + shorten(b.Text, 40) + "”"
}

func shorten(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// find locates a block in secs.
func find(secs []blockSection, id string) (si, bi int, ok bool) {
	for si := range secs {
		for bi, b := range secs[si].Blocks {
			if b.ID == id {
				return si, bi, true
			}
		}
	}
	return 0, 0, false
}

func insertAt(sec *blockSection, at int, b *models.Block) {
	at = min(max(at, 0), len(sec.Blocks))
	sec.Blocks = append(sec.Blocks[:at], append([]*models.Block{b}, sec.Blocks[at:]...)...)
}

// Anchor says where a block goes: before or after another block, or at the
// end of a section when no block is named.
type Anchor struct {
	BlockID string `json:"block_id"`
	After   bool   `json:"after"`
	Section *int   `json:"section"`
}

// place puts b into secs at the anchor (at the very end when it names nothing usable).
func place(secs *[]blockSection, b *models.Block, a Anchor) {
	if a.BlockID != "" {
		if si, bi, ok := find(*secs, a.BlockID); ok {
			if a.After {
				bi++
			}
			insertAt(&(*secs)[si], bi, b)
			return
		}
	}
	if len(*secs) == 0 {
		*secs = append(*secs, blockSection{})
	}
	si := len(*secs) - 1
	if a.Section != nil && *a.Section >= 0 && *a.Section < len(*secs) {
		si = *a.Section
	}
	sec := &(*secs)[si]
	insertAt(sec, len(sec.Blocks), b)
}

// copyCurrentTake gives block to a copy of from's current recording.
func copyCurrentTake(tx *gorm.DB, from, to *models.Block) error {
	if from.CurrentTakeID == nil {
		return nil
	}
	var t models.Take
	if err := tx.First(&t, "id = ?", *from.CurrentTakeID).Error; err != nil {
		return err
	}
	old := t.ID
	t.ID, t.BlockID, t.CreatedAt = uuid.NewString(), to.ID, time.Time{}
	if err := tx.Create(&t).Error; err != nil {
		return err
	}
	if err := tx.Exec(`INSERT INTO take_audio (take_id, pcm) SELECT ?, pcm FROM take_audio WHERE take_id = ?`, t.ID, old).Error; err != nil {
		return err
	}
	to.CurrentTakeID = &t.ID
	return tx.Model(&models.Block{}).Where("id = ?", to.ID).Update("current_take_id", t.ID).Error
}

// InsertClip places one of the greeting's kept files at the anchor as an
// [audio: …] block.
func (s *Store) InsertClip(ctx context.Context, greetingID, fileID string, at Anchor, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var f models.File
		if err := tx.Omit("data").First(&f, "id = ? AND greeting_id = ?", fileID, greetingID).Error; err != nil {
			return notFound(err, "file")
		}
		// The script names the clip, so the name must be one a script can hold
		// and no other file of the greeting may answer to it.
		files, err := s.clipFiles(tx, greetingID)
		if err != nil {
			return err
		}
		name := script.ClipName(f.Name)
		if other, ok := files[name]; f.Name != name || (ok && other.ID != f.ID) {
			if name, err = s.uniqueFileName(tx.Where("id <> ?", f.ID), greetingID, f.Name); err != nil {
				return err
			}
			if err := tx.Model(&models.File{}).Where("id = ?", f.ID).Update("name", name).Error; err != nil {
				return err
			}
		}
		secs, err := loadSections(tx, &g)
		if err != nil {
			return err
		}
		place(&secs, &models.Block{Kind: script.KindClip, Text: name}, at)
		changed, err := s.writeSections(tx, &g, secs, userID)
		if err != nil || !changed {
			return err
		}
		return s.record(tx, &g, models.RevTimeline, "Added the clip "+shorten(name, 40), nil, userID)
	})
}
