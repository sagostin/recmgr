package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"recording-manager/internal/models"
)

// ---- Voice samples: cached auditions of a voice ---------------------------------------

// DefaultSampleText is what a voice says when no text is given.
const DefaultSampleText = "Thank you for calling. Your call is important to us. Please stay on the line, and the next available member of our team will be with you shortly."

const (
	maxSampleText = 300                 // keeps an audition cheap
	sampleKeep    = 90 * 24 * time.Hour // samples nobody played for this long are dropped
)

// SampleText tidies the text a sample says and checks its length; empty means
// the default.
func SampleText(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return DefaultSampleText, nil
	}
	if utf8.RuneCountInString(text) > maxSampleText {
		return "", fmt.Errorf("%w: a sample can be at most %d characters", ErrInvalid, maxSampleText)
	}
	return text, nil
}

// SampleSpeed is the speed a sample is rendered at: 1 unless set, within what
// the editor allows.
func SampleSpeed(speed float64) float64 {
	if speed <= 0 {
		return 1
	}
	return min(max(speed, 0.5), 2)
}

// sampleKeys returns the variant (the provider's setup, the text and the speed)
// and the key (the variant plus the voice). Changing the provider's model,
// endpoint or options makes new samples.
func sampleKeys(p models.Provider, voice, text string, speed float64) (variant, key string) {
	opts, _ := json.Marshal(p.Options.V) // map keys marshal sorted
	h := func(parts ...string) string {
		sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		return hex.EncodeToString(sum[:])
	}
	variant = h(p.ID, p.Type, p.BaseURL, p.Model, string(opts), strconv.FormatFloat(speed, 'f', 2, 64), text)
	return variant, h(variant, voice)
}

// Render makes a sample's audio as internal PCM.
type Render func(ctx context.Context) ([]byte, error)

// VoiceSample returns a voice saying text, from the cache or rendered once and
// kept. cached reports whether it came from the cache.
func (s *Store) VoiceSample(ctx context.Context, providerID, voice, text string, speed float64, render Render) (pcm []byte, cached bool, err error) {
	if voice == "" {
		return nil, false, fmt.Errorf("%w: choose a voice to hear", ErrInvalid)
	}
	p, err := s.GetProvider(ctx, providerID)
	if err != nil {
		return nil, false, err
	}
	variant, key := sampleKeys(p, voice, text, speed)
	db := s.db.WithContext(ctx)
	var vs models.VoiceSample
	err = db.First(&vs, "key = ?", key).Error
	if err == nil {
		db.Model(&vs).Update("last_used_at", time.Now())
		return vs.PCM, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, err
	}
	// Two clicks on the same voice make one render, not two.
	v, err, _ := s.samples.Do(key, func() (any, error) {
		// Shared by every caller waiting on this key, so not tied to the first one's request.
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		db := s.db.WithContext(rctx)
		pcm, err := render(rctx)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		row := models.VoiceSample{Key: key, Variant: variant, ProviderID: p.ID, Voice: voice, Text: text, PCM: pcm, LastUsedAt: now}
		if err := db.Exec(`INSERT INTO voice_samples (key, variant, provider_id, voice, text, pcm, created_at, last_used_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (key) DO NOTHING`,
			row.Key, row.Variant, row.ProviderID, row.Voice, row.Text, row.PCM, now, now).Error; err != nil {
			return nil, err
		}
		db.Where("last_used_at < ?", now.Add(-sampleKeep)).Delete(&models.VoiceSample{})
		return pcm, nil
	})
	if err != nil {
		return nil, false, err
	}
	return v.([]byte), false, nil
}

// CachedSampleVoices lists the voices that already have a sample of text at
// speed with the provider's current setup, so they play at once and for free.
func (s *Store) CachedSampleVoices(ctx context.Context, providerID, text string, speed float64) ([]string, error) {
	p, err := s.GetProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	variant, _ := sampleKeys(p, "", text, speed)
	out := []string{}
	err = s.db.WithContext(ctx).Model(&models.VoiceSample{}).Where("variant = ?", variant).Order("voice").Pluck("voice", &out).Error
	return out, err
}
