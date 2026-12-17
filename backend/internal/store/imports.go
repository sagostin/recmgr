package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// Clip is a finished recording for one speech block of an imported greeting.
type Clip struct {
	Label string // shown as the take's voice, e.g. "Murf: block 3"
	PCM   []byte
}

// ImportSpec describes a greeting brought in from another studio.
type ImportSpec struct {
	Name       string
	Source     string // "ElevenLabs Studio", "Murf", "Files"
	CustomerID *string
	ProjectID  *string
	Provider   string
	Voice      string
	Tags       []string
	Script     string
	Variables  map[string]string
	// Clips are attached to the script's speech blocks in order.
	Clips []Clip
	// Files are kept with the greeting as they are.
	Files []models.File
}

// ImportGreeting creates a greeting with recordings already in place. It returns
// the greeting id and notes on anything that did not line up.
func (s *Store) ImportGreeting(ctx context.Context, in ImportSpec, userID string) (string, []string, error) {
	var notes []string
	g := models.Greeting{ID: uuid.NewString(), Name: strings.TrimSpace(in.Name), Script: in.Script, Provider: in.Provider, Voice: in.Voice,
		Version: 1, CreatedBy: &userID, UpdatedBy: &userID, Settings: models.JSONB[models.Settings]{V: models.DefaultSettings()}}
	g.Tags.V = NormalizeTags(in.Tags)
	g.Variables.V = in.Variables
	if g.Variables.V == nil {
		g.Variables.V = map[string]string{}
	}
	if g.Name == "" {
		g.Name = "Imported greeting"
	}
	if g.Provider == "" {
		g.Provider = "local"
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := placeGreeting(tx, &g, in.CustomerID, in.ProjectID); err != nil {
			return err
		}
		if err := tx.Create(&g).Error; err != nil {
			return err
		}
		if err := s.saveScript(tx, &g, g.Script, false, userID); err != nil {
			return err
		}
		var speech []models.Block
		if err := tx.Where("greeting_id = ? AND kind = ?", g.ID, script.KindSpeech).Order("section_index, position").Find(&speech).Error; err != nil {
			return err
		}
		now := time.Now()
		for i, c := range in.Clips {
			if i >= len(speech) {
				// More recordings than blocks: keep the rest as files.
				in.Files = append(in.Files, models.File{Name: fmt.Sprintf("%s.wav", c.Label), Source: in.Source, Mime: "audio/wav",
					DurationMs: audio.DurationMs(c.PCM), Data: audio.WAV(c.PCM)})
				continue
			}
			b := speech[i]
			t := models.Take{ID: uuid.NewString(), BlockID: b.ID, Status: models.TakeReady, Provider: "upload", CreatedBy: &userID,
				Voice: c.Label, Text: b.Text, Speed: 1, SpecHash: "upload", DurationMs: audio.DurationMs(c.PCM),
				TrimmedMs: audio.DurationMs(audio.Trim(c.PCM)), FinishedAt: &now}
			if err := tx.Create(&t).Error; err != nil {
				return err
			}
			if err := tx.Create(&models.TakeAudio{TakeID: t.ID, PCM: c.PCM}).Error; err != nil {
				return err
			}
			if err := tx.Model(&b).Update("current_take_id", t.ID).Error; err != nil {
				return err
			}
		}
		if n := len(in.Clips) - len(speech); n > 0 {
			notes = append(notes, fmt.Sprintf("%d more recording%s than blocks; the extra ones are kept as files.", n, plural(n)))
		}
		for _, f := range in.Files {
			f.ID, f.GreetingID, f.CreatedBy, f.Size = uuid.NewString(), g.ID, &userID, len(f.Data)
			if f.Source == "" {
				f.Source = in.Source
			}
			if err := tx.Create(&f).Error; err != nil {
				return err
			}
		}
		return s.record(tx, &g, models.RevCreated, "Imported from "+in.Source, nil, userID)
	})
	return g.ID, notes, err
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
