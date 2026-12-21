// Package tts contains text-to-speech adapters. Each configured provider row
// (models.Provider with kind=tts) picks one adapter type and supplies its
// endpoint, key, model and options.
package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Request struct {
	Text         string
	Voice        string
	Model        string
	Instructions string
	Speed        float64
	// PrevText and NextText are the words read just before and after this text.
	// Providers that accept context use them to keep one delivery across clips.
	PrevText string
	NextText string
}

// Audio is provider output. RawRate > 0 means Data is raw mono s16le PCM at
// that rate; otherwise Data is a container (wav/mp3/...) for ffmpeg to decode.
type Audio struct {
	Data    []byte
	RawRate int
}

type Voice struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Language    string `json:"language,omitempty"`
	Gender      string `json:"gender,omitempty"`
	Description string `json:"description,omitempty"`
}

type Adapter interface {
	Synthesize(ctx context.Context, r Request) (Audio, error)
	Voices(ctx context.Context) ([]Voice, error)
}

// Config is what a provider row supplies to its adapter.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Options map[string]string
	Espeak  string // path to espeak-ng (local adapter)
}

type Field struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder,omitempty"`
	Help        string `json:"help,omitempty"`
}

// Type describes an adapter for the Providers UI.
type Type struct {
	ID             string  `json:"id"`
	Label          string  `json:"label"`
	Description    string  `json:"description"`
	NeedsKey       bool    `json:"needs_key"`
	DefaultBaseURL string  `json:"default_base_url"`
	DefaultModel   string  `json:"default_model"`
	DefaultVoice   string  `json:"default_voice"`
	Options        []Field `json:"options"`
	SupportsStyle  bool    `json:"supports_style"`
	new            func(Config) Adapter
}

var Types = []Type{
	{
		ID: "openai", Label: "OpenAI-compatible", NeedsKey: true,
		Description:    "OpenAI /audio/speech, or any compatible server (Azure OpenAI, Kokoro-FastAPI, openedai-speech…).",
		DefaultBaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-4o-mini-tts", DefaultVoice: "coral", SupportsStyle: true,
		Options: []Field{
			{Key: "voices", Label: "Voice list", Placeholder: "alloy, coral, nova", Help: "Comma-separated, for servers without a voice list."},
			{Key: "response_format", Label: "Response format", Placeholder: "pcm", Help: "pcm (24 kHz raw), wav or mp3."},
			{Key: "auth_header", Label: "Auth header", Placeholder: "Authorization", Help: "Use api-key for Azure OpenAI."},
		},
		new: func(c Config) Adapter { return &openAI{c} },
	},
	{
		ID: "elevenlabs", Label: "ElevenLabs", NeedsKey: true,
		Description:    "ElevenLabs text-to-speech. [audio tags] in the script are passed through.",
		DefaultBaseURL: "https://api.elevenlabs.io", DefaultModel: "eleven_multilingual_v2", DefaultVoice: "21m00Tcm4TlvDq8ikWAM",
		Options: []Field{
			{Key: "stability", Label: "Stability", Placeholder: "0.5"},
			{Key: "similarity_boost", Label: "Similarity boost", Placeholder: "0.75"},
			{Key: "style", Label: "Style exaggeration", Placeholder: "0"},
			{Key: "seed", Label: "Seed", Placeholder: "e.g. 42", Help: "Same seed for every block makes the reading more consistent."},
		},
		new: func(c Config) Adapter { return &elevenLabs{c} },
	},
	{
		ID: "murf", Label: "Murf", NeedsKey: true,
		Description:    "Murf text-to-speech (Falcon voices). The voice is a Murf voice ID such as en-US-natalie.",
		DefaultBaseURL: "https://api.murf.ai", DefaultModel: "falcon-2.1", DefaultVoice: "en-US-natalie",
		Options: []Field{
			{Key: "style", Label: "Style", Placeholder: "Conversational", Help: "A Murf voice style. A block's [style: …] overrides it when it is a single style name."},
			{Key: "locale", Label: "Locale", Placeholder: "en-US", Help: "For multilingual voices."},
		},
		new: func(c Config) Adapter { return &murf{c} },
	},
	{
		ID: "deepgram", Label: "Deepgram Aura", NeedsKey: true,
		Description:    "Deepgram Aura text-to-speech. The voice is the Aura model name.",
		DefaultBaseURL: "https://api.deepgram.com", DefaultVoice: "aura-2-thalia-en",
		new: func(c Config) Adapter { return &deepgram{c} },
	},
	{
		ID: "google", Label: "Google Cloud TTS", NeedsKey: true,
		Description:    "Google Cloud Text-to-Speech with an API key.",
		DefaultBaseURL: "https://texttospeech.googleapis.com", DefaultVoice: "en-US-Neural2-F",
		new: func(c Config) Adapter { return &google{c} },
	},
	{
		ID: "azure", Label: "Azure AI Speech", NeedsKey: true,
		Description:  "Microsoft Azure neural voices.",
		DefaultVoice: "en-US-AvaMultilingualNeural",
		Options:      []Field{{Key: "region", Label: "Region", Placeholder: "eastus", Help: "Used when no base URL is set."}},
		new:          func(c Config) Adapter { return &azure{c} },
	},
	{
		ID: "espeak", Label: "Local (espeak-ng)",
		Description:  "Offline robotic voice bundled in the container. Good for drafts and testing.",
		DefaultVoice: "en-us",
		new:          func(c Config) Adapter { return &espeak{c} },
	},
	{
		ID: "tone", Label: "Test tone",
		Description: "No speech: a beep the length of the text. For testing timing without spending credits.",
		new:         func(c Config) Adapter { return tone{} },
	},
}

func TypeByID(id string) (Type, bool) {
	for _, t := range Types {
		if t.ID == id {
			return t, true
		}
	}
	return Type{}, false
}

// New builds an adapter, filling in the type's defaults.
func New(typ string, c Config) (Adapter, error) {
	t, ok := TypeByID(typ)
	if !ok {
		return nil, fmt.Errorf("unknown TTS type %q", typ)
	}
	if c.BaseURL == "" {
		c.BaseURL = t.DefaultBaseURL
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	if c.Model == "" {
		c.Model = t.DefaultModel
	}
	if c.Options == nil {
		c.Options = map[string]string{}
	}
	if t.NeedsKey && c.APIKey == "" {
		return nil, fmt.Errorf("%s needs an API key", t.Label)
	}
	return t.new(c), nil
}

var client = &http.Client{Timeout: 120 * time.Second}

func doJSON(ctx context.Context, method, url string, headers map[string]string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			rd = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	if body != nil && headers["Content-Type"] == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 400 {
			msg = msg[:400] + "…"
		}
		return nil, fmt.Errorf("%s returned %d: %s", req.URL.Host, resp.StatusCode, msg)
	}
	return data, nil
}

// joinURL appends a path to a base that may carry a query string (Azure OpenAI's ?api-version=).
func joinURL(base, path string) string {
	if i := strings.Index(base, "?"); i >= 0 {
		return base[:i] + path + base[i:]
	}
	return base + path
}

var tagRe = regexp.MustCompile(`\[[^\]]*\]`)

// StripTags removes [bracket] cues for providers that would read them aloud.
func StripTags(s string) string {
	return strings.Join(strings.Fields(tagRe.ReplaceAllString(s, " ")), " ")
}

func clamp(v, lo, hi float64) float64 {
	return max(lo, min(hi, v))
}

func staticVoices(ids ...string) []Voice {
	out := make([]Voice, len(ids))
	for i, id := range ids {
		out[i] = Voice{ID: id, Name: id}
	}
	return out
}
