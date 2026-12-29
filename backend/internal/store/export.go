package store

import (
	"context"
	"fmt"
	"strings"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// ExportFile is one piece of a split export: a block or a section.
type ExportFile struct {
	Name         string // base filename without extension, e.g. "03-menu-2"
	Section      string
	Text         string
	PCM          []byte
	SectionIndex int
}

// SplitExport returns a greeting's audio as separate pieces.
// by is "block" (each speech block's current take and each clip, pauses left out),
// "section" (each section assembled with its pauses and gaps) or "part" (the
// full mix, tracks included, cut at the timeline's splits).
func (s *Store) SplitExport(ctx context.Context, greetingID, by string) ([]ExportFile, models.Settings, error) {
	g, err := s.getGreeting(ctx, greetingID)
	if err != nil {
		return nil, models.Settings{}, err
	}
	st := g.Settings.V
	if by == "part" {
		out, err := s.partExport(ctx, g)
		return out, st, err
	}
	var blocks []models.Block
	if err := s.db.WithContext(ctx).Where("greeting_id = ?", greetingID).Order("section_index, position").Find(&blocks).Error; err != nil {
		return nil, st, err
	}

	if by == "section" {
		var out []ExportFile
		seen := map[int]bool{}
		for _, b := range blocks {
			if seen[b.SectionIndex] {
				continue
			}
			seen[b.SectionIndex] = true
			pcm, _, err := s.Assemble(ctx, greetingID, b.SectionIndex)
			if err != nil {
				return nil, st, err
			}
			out = append(out, ExportFile{
				Name:         sectionFileName(b.SectionIndex, b.SectionTitle),
				Section:      b.SectionTitle,
				SectionIndex: b.SectionIndex,
				PCM:          pcm,
			})
		}
		return out, st, nil
	}

	pcm, missing, err := s.blockAudio(ctx, greetingID, blocks)
	if err != nil {
		return nil, st, err
	}
	if len(missing) > 0 {
		return nil, st, &MissingError{missing}
	}
	var out []ExportFile
	n, inSection, lastSection := 0, 0, -1
	for _, b := range blocks {
		if !audible(b.Kind) {
			continue
		}
		n++
		if b.SectionIndex != lastSection {
			inSection, lastSection = 0, b.SectionIndex
		}
		inSection++
		out = append(out, ExportFile{
			Name:         blockFileName(n, b.SectionIndex, b.SectionTitle, inSection),
			Section:      b.SectionTitle,
			SectionIndex: b.SectionIndex,
			Text:         exportText(b, g.Variables.V),
			PCM:          clip(b, pcm[b.ID], st),
		})
	}
	return out, st, nil
}

// partExport is the greeting as it plays, one file per part between its splits.
func (s *Store) partExport(ctx context.Context, g *models.Greeting) ([]ExportFile, error) {
	mix, _, err := s.Assemble(ctx, g.ID, -1)
	if err != nil {
		return nil, err
	}
	a, err := s.arrange(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	var out []ExportFile
	for _, p := range partsOf(a.cuts, a.total, a.lead, a.raw, a.spans) {
		f := ExportFile{Name: p.Name, Section: p.section, PCM: mix}
		if len(a.cuts) > 0 {
			f.PCM = audio.Slice(mix, p.StartMs, p.StartMs+p.DurationMs, partFadeMs)
		}
		var text []string
		for _, i := range p.blocks {
			text = append(text, exportText(a.raw[i], g.Variables.V))
		}
		f.Text = strings.Join(text, " ")
		out = append(out, f)
	}
	return out, nil
}

// BlockExport returns one speech block's current recording.
func (s *Store) BlockExport(ctx context.Context, blockID string) (ExportFile, string, models.Settings, error) {
	var b models.Block
	if err := s.db.WithContext(ctx).First(&b, "id = ?", blockID).Error; err != nil {
		return ExportFile{}, "", models.Settings{}, notFound(err, "block")
	}
	g, err := s.getGreeting(ctx, b.GreetingID)
	if err != nil {
		return ExportFile{}, "", models.Settings{}, err
	}
	st := g.Settings.V
	if !audible(b.Kind) {
		return ExportFile{}, "", st, fmt.Errorf("%w: pauses have no recording", ErrInvalid)
	}
	audios, missing, err := s.blockAudio(ctx, b.GreetingID, []models.Block{b})
	if err != nil {
		return ExportFile{}, "", st, err
	}
	if len(missing) > 0 {
		return ExportFile{}, "", st, &MissingError{missing}
	}
	pcm := audios[b.ID]
	// Number it the same way the per-block zip does.
	var all []models.Block
	s.db.WithContext(ctx).Select("id", "section_index").
		Where("greeting_id = ? AND kind IN ?", b.GreetingID, []string{script.KindSpeech, script.KindClip}).Order("section_index, position").Find(&all)
	n, inSection := 0, 0
	for _, x := range all {
		n++
		if x.SectionIndex == b.SectionIndex {
			inSection++
		}
		if x.ID == b.ID {
			break
		}
	}
	return ExportFile{
		Name:    blockFileName(n, b.SectionIndex, b.SectionTitle, inSection),
		Section: b.SectionTitle, SectionIndex: b.SectionIndex, Text: exportText(b, g.Variables.V),
		PCM: clip(b, pcm, st),
	}, g.Name, st, nil
}

// clip applies the greeting's silence trimming (never to an imported clip)
// and the block's cuts to a lone block, as the full greeting would play it.
func clip(b models.Block, pcm []byte, st models.Settings) []byte {
	if st.TrimSilence && b.Kind != script.KindClip {
		pcm = audio.Trim(pcm)
	}
	return audio.Cut(pcm, b.TrimStartMs, b.TrimEndMs)
}

// exportText is what index.csv says a block's file holds.
func exportText(b models.Block, vars map[string]string) string {
	if b.Kind == script.KindClip {
		return "[audio: " + b.Text + "]"
	}
	return script.ApplyVariables(b.Text, vars)
}

func sectionPart(index int, title string) string {
	if t := slugify(title); t != "" {
		return t
	}
	return fmt.Sprintf("section-%d", index+1)
}

func sectionFileName(index int, title string) string {
	return fmt.Sprintf("%02d-%s", index+1, sectionPart(index, title))
}

func blockFileName(n, section int, title string, inSection int) string {
	return fmt.Sprintf("%02d-%s-%d", n, sectionPart(section, title), inSection)
}
