package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"recording-manager/internal/config"
	"recording-manager/internal/llm"
	"recording-manager/internal/models"
	"recording-manager/internal/tts"
)

// ProviderView is what the API returns: never the key itself.
type ProviderView struct {
	models.Provider
	HasKey    bool   `json:"has_key"`
	KeyHint   string `json:"key_hint"`
	TypeLabel string `json:"type_label"`
	Ready     bool   `json:"ready"`
	Problem   string `json:"problem,omitempty"`
	// TTS only
	DefaultVoice  string `json:"default_voice,omitempty"`
	SupportsStyle bool   `json:"supports_style,omitempty"`
}

func (s *Store) viewProvider(p models.Provider) ProviderView {
	v := ProviderView{Provider: p, HasKey: p.APIKey != ""}
	if n := len(p.APIKey); n > 8 {
		v.KeyHint = "…" + p.APIKey[n-4:]
	}
	var err error
	switch p.Kind {
	case models.KindTTS:
		t, _ := tts.TypeByID(p.Type)
		v.TypeLabel, v.DefaultVoice, v.SupportsStyle = t.Label, t.DefaultVoice, t.SupportsStyle
		if dv := p.Options.V["default_voice"]; dv != "" {
			v.DefaultVoice = dv
		}
		_, err = s.buildTTS(p, "")
	case models.KindLLM:
		t, _ := llm.TypeByID(p.Type)
		v.TypeLabel = t.Label
		_, err = s.buildLLM(p)
	}
	if !p.Enabled {
		err = errors.New("disabled")
	}
	v.Ready = err == nil
	if err != nil {
		v.Problem = err.Error()
	}
	return v
}

func (s *Store) ListProviders(ctx context.Context, kind string) ([]ProviderView, error) {
	var rows []models.Provider
	q := s.db.WithContext(ctx).Order("kind, label")
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ProviderView, len(rows))
	for i, r := range rows {
		out[i] = s.viewProvider(r)
	}
	return out, nil
}

func (s *Store) GetProvider(ctx context.Context, id string) (models.Provider, error) {
	var p models.Provider
	err := s.db.WithContext(ctx).First(&p, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, fmt.Errorf("provider %q %w", id, ErrNotFound)
	}
	return p, err
}

type ProviderInput struct {
	ID      *string           `json:"id"`
	Label   *string           `json:"label"`
	Kind    *string           `json:"kind"`
	Type    *string           `json:"type"`
	BaseURL *string           `json:"base_url"`
	APIKey  *string           `json:"api_key"` // nil = keep, "" = clear
	Model   *string           `json:"model"`
	Options map[string]string `json:"options"`
	Enabled *bool             `json:"enabled"`
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *Store) CreateProvider(ctx context.Context, in ProviderInput) (ProviderView, error) {
	p := models.Provider{Enabled: true}
	if in.Kind == nil || in.Type == nil || in.Label == nil {
		return ProviderView{}, fmt.Errorf("%w: kind, type and label are required", ErrInvalid)
	}
	p.Kind, p.Type, p.Label = *in.Kind, *in.Type, strings.TrimSpace(*in.Label)
	switch p.Kind {
	case models.KindTTS:
		if _, ok := tts.TypeByID(p.Type); !ok {
			return ProviderView{}, fmt.Errorf("%w: unknown TTS type %q", ErrInvalid, p.Type)
		}
	case models.KindLLM:
		if _, ok := llm.TypeByID(p.Type); !ok {
			return ProviderView{}, fmt.Errorf("%w: unknown LLM type %q", ErrInvalid, p.Type)
		}
	default:
		return ProviderView{}, fmt.Errorf("%w: kind must be tts or llm", ErrInvalid)
	}
	p.ID = slugify(p.Label)
	if in.ID != nil && slugify(*in.ID) != "" {
		p.ID = slugify(*in.ID)
	}
	if p.ID == "" {
		return ProviderView{}, fmt.Errorf("%w: label is required", ErrInvalid)
	}
	applyProviderInput(&p, in)
	if err := s.db.WithContext(ctx).Create(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return ProviderView{}, fmt.Errorf("%w: a provider with id %q already exists", ErrInvalid, p.ID)
		}
		return ProviderView{}, err
	}
	return s.viewProvider(p), nil
}

func applyProviderInput(p *models.Provider, in ProviderInput) {
	if in.Label != nil && strings.TrimSpace(*in.Label) != "" {
		p.Label = strings.TrimSpace(*in.Label)
	}
	if in.BaseURL != nil {
		p.BaseURL = strings.TrimSpace(*in.BaseURL)
	}
	if in.APIKey != nil {
		p.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if in.Model != nil {
		p.Model = strings.TrimSpace(*in.Model)
	}
	if in.Options != nil {
		p.Options.V = in.Options
	}
	if p.Options.V == nil {
		p.Options.V = map[string]string{}
	}
	if in.Enabled != nil {
		p.Enabled = *in.Enabled
	}
}

func (s *Store) UpdateProvider(ctx context.Context, id string, in ProviderInput) (ProviderView, error) {
	p, err := s.GetProvider(ctx, id)
	if err != nil {
		return ProviderView{}, err
	}
	applyProviderInput(&p, in)
	if err := s.db.WithContext(ctx).Save(&p).Error; err != nil {
		return ProviderView{}, err
	}
	s.voices.Delete(id)
	return s.viewProvider(p), nil
}

func (s *Store) DeleteProvider(ctx context.Context, id string) error {
	s.voices.Delete(id)
	return s.db.WithContext(ctx).Delete(&models.Provider{}, "id = ?", id).Error
}

func (s *Store) buildTTS(p models.Provider, modelOverride string) (tts.Adapter, error) {
	model := p.Model
	if modelOverride != "" {
		model = modelOverride
	}
	return tts.New(p.Type, tts.Config{BaseURL: p.BaseURL, APIKey: p.APIKey, Model: model, Options: p.Options.V, Espeak: s.cfg.Espeak})
}

func (s *Store) buildLLM(p models.Provider) (llm.Adapter, error) {
	return llm.New(p.Type, llm.Config{BaseURL: p.BaseURL, APIKey: p.APIKey, Model: p.Model, Options: p.Options.V})
}

func (s *Store) TTSAdapter(ctx context.Context, id, modelOverride string) (tts.Adapter, error) {
	p, err := s.GetProvider(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("the voice provider %q has been removed", id)
	}
	if err != nil {
		return nil, err
	}
	if p.Kind != models.KindTTS {
		return nil, fmt.Errorf("%q is not a voice provider", p.Label)
	}
	if !p.Enabled {
		return nil, fmt.Errorf("the voice provider %q is turned off", p.Label)
	}
	return s.buildTTS(p, modelOverride)
}

func (s *Store) LLMAdapter(ctx context.Context, id string) (llm.Adapter, error) {
	p, err := s.GetProvider(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Kind != models.KindLLM || !p.Enabled {
		return nil, fmt.Errorf("provider %q is not an enabled AI writer", id)
	}
	return s.buildLLM(p)
}

type voiceEntry struct {
	at     time.Time
	voices []tts.Voice
}

// Voices lists a provider's voices, cached for ten minutes.
func (s *Store) Voices(ctx context.Context, id string) ([]tts.Voice, error) {
	if e, ok := s.voices.Load(id); ok && time.Since(e.(voiceEntry).at) < 10*time.Minute {
		return e.(voiceEntry).voices, nil
	}
	a, err := s.TTSAdapter(ctx, id, "")
	if err != nil {
		return nil, err
	}
	v, err := a.Voices(ctx)
	if err != nil {
		return nil, err
	}
	s.voices.Store(id, voiceEntry{time.Now(), v})
	return v, nil
}

// SeedProviders creates provider rows from env vars. Existing rows (by id) are left alone,
// so edits made in the UI survive restarts.
// Built-in offline voices. They are for checking scripts and timing, not for
// customer-facing recordings, and their names say so.
var builtinLabels = map[string]string{
	"tone":  "Test tone (beeps)",
	"local": "Built-in test voice (robotic)",
}

// Labels these rows had in earlier versions; renamed on startup unless someone changed them.
var oldBuiltinLabels = map[string]string{"tone": "Test tone", "local": "Local voice (espeak-ng)"}

func (s *Store) SeedProviders(ctx context.Context, c config.Config) error {
	seeds := []models.Provider{
		{ID: "tone", Label: builtinLabels["tone"], Kind: models.KindTTS, Type: "tone"},
		{ID: "local", Label: builtinLabels["local"], Kind: models.KindTTS, Type: "espeak"},
	}
	add := func(cond bool, p models.Provider) {
		if cond {
			seeds = append(seeds, p)
		}
	}
	add(c.OpenAIKey != "", models.Provider{ID: "openai-tts", Label: "OpenAI voices", Kind: models.KindTTS, Type: "openai", BaseURL: c.OpenAIBaseURL, APIKey: c.OpenAIKey, Model: c.OpenAITTSModel})
	add(c.OpenAIKey != "", models.Provider{ID: "openai", Label: "OpenAI", Kind: models.KindLLM, Type: "openai", BaseURL: c.OpenAIBaseURL, APIKey: c.OpenAIKey, Model: c.OpenAIChatModel})
	add(c.ElevenLabsKey != "", models.Provider{ID: "elevenlabs", Label: "ElevenLabs", Kind: models.KindTTS, Type: "elevenlabs", APIKey: c.ElevenLabsKey, Model: c.ElevenLabsModel})
	add(c.DeepgramKey != "", models.Provider{ID: "deepgram", Label: "Deepgram Aura", Kind: models.KindTTS, Type: "deepgram", APIKey: c.DeepgramKey})
	add(c.GoogleKey != "", models.Provider{ID: "google", Label: "Google Cloud TTS", Kind: models.KindTTS, Type: "google", APIKey: c.GoogleKey})
	add(c.AzureKey != "", models.Provider{ID: "azure", Label: "Azure Speech", Kind: models.KindTTS, Type: "azure", APIKey: c.AzureKey, Options: models.JSONB[map[string]string]{V: map[string]string{"region": c.AzureRegion}}})
	add(c.AnthropicKey != "", models.Provider{ID: "claude", Label: "Claude", Kind: models.KindLLM, Type: "anthropic", APIKey: c.AnthropicKey, Model: c.AnthropicModel})
	for i := range seeds {
		seeds[i].Enabled = true
		if seeds[i].Options.V == nil {
			seeds[i].Options.V = map[string]string{}
		}
	}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&seeds).Error; err != nil {
		return err
	}
	for id, old := range oldBuiltinLabels {
		if err := s.db.WithContext(ctx).Model(&models.Provider{}).Where("id = ? AND label = ?", id, old).
			Update("label", builtinLabels[id]).Error; err != nil {
			return err
		}
	}
	return nil
}
