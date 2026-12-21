package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/url"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// ---- OpenAI-compatible -------------------------------------------------------

type openAI struct{ c Config }

func (p *openAI) headers() map[string]string {
	h := p.c.Options["auth_header"]
	if h == "" || strings.EqualFold(h, "authorization") {
		return map[string]string{"Authorization": "Bearer " + p.c.APIKey}
	}
	return map[string]string{h: p.c.APIKey}
}

func (p *openAI) Synthesize(ctx context.Context, r Request) (Audio, error) {
	format := p.c.Options["response_format"]
	if format == "" {
		format = "pcm"
	}
	body := map[string]any{"model": p.c.Model, "input": StripTags(r.Text), "voice": r.Voice, "response_format": format}
	if r.Speed != 0 && r.Speed != 1 {
		body["speed"] = clamp(r.Speed, 0.25, 4)
	}
	if r.Instructions != "" && strings.HasPrefix(p.c.Model, "gpt-") {
		body["instructions"] = r.Instructions
	}
	data, err := doJSON(ctx, "POST", joinURL(p.c.BaseURL, "/audio/speech"), p.headers(), body)
	if err != nil {
		return Audio{}, err
	}
	if format == "pcm" {
		return Audio{Data: data, RawRate: 24000}, nil
	}
	return Audio{Data: data}, nil
}

func (p *openAI) Voices(ctx context.Context) ([]Voice, error) {
	if list := p.c.Options["voices"]; list != "" {
		var ids []string
		for _, v := range strings.Split(list, ",") {
			if v = strings.TrimSpace(v); v != "" {
				ids = append(ids, v)
			}
		}
		return staticVoices(ids...), nil
	}
	return staticVoices("alloy", "ash", "ballad", "coral", "echo", "fable", "nova", "onyx", "sage", "shimmer", "verse"), nil
}

// ---- ElevenLabs --------------------------------------------------------------

type elevenLabs struct{ c Config }

func (p *elevenLabs) Synthesize(ctx context.Context, r Request) (Audio, error) {
	settings := map[string]any{}
	if r.Speed != 0 && r.Speed != 1 {
		settings["speed"] = clamp(r.Speed, 0.7, 1.2)
	}
	for _, k := range []string{"stability", "similarity_boost", "style"} {
		if f, err := strconv.ParseFloat(p.c.Options[k], 64); err == nil {
			settings[k] = f
		}
	}
	body := map[string]any{"text": r.Text, "model_id": p.c.Model}
	// Without context each block is read as a standalone utterance, so lines of
	// one greeting come back in different tones. The neighbouring text lets
	// ElevenLabs carry the same delivery across them.
	if r.PrevText != "" {
		body["previous_text"] = r.PrevText
	}
	if r.NextText != "" {
		body["next_text"] = r.NextText
	}
	if seed, err := strconv.ParseUint(strings.TrimSpace(p.c.Options["seed"]), 10, 32); err == nil {
		body["seed"] = seed
	}
	if len(settings) > 0 {
		body["voice_settings"] = settings
	}
	u := fmt.Sprintf("%s/v1/text-to-speech/%s?output_format=pcm_24000", p.c.BaseURL, url.PathEscape(r.Voice))
	if strings.TrimSpace(r.Voice) == "" {
		return Audio{}, fmt.Errorf("no ElevenLabs voice is set: pick a voice")
	}
	data, err := doJSON(ctx, "POST", u, map[string]string{"xi-api-key": p.c.APIKey}, body)
	if err != nil {
		if msg := err.Error(); strings.Contains(msg, "voice_not_found") || strings.Contains(msg, "returned 404") {
			return Audio{}, fmt.Errorf("ElevenLabs can't find the voice %q: it may have been deleted or isn't in this account. Pick another voice", r.Voice)
		}
		return Audio{}, err
	}
	return Audio{Data: data, RawRate: 24000}, nil
}

func (p *elevenLabs) Voices(ctx context.Context) ([]Voice, error) {
	data, err := doJSON(ctx, "GET", p.c.BaseURL+"/v1/voices", map[string]string{"xi-api-key": p.c.APIKey}, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Voices []struct {
			VoiceID     string            `json:"voice_id"`
			Name        string            `json:"name"`
			Description string            `json:"description"`
			Labels      map[string]string `json:"labels"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(resp.Voices))
	for _, v := range resp.Voices {
		out = append(out, Voice{ID: v.VoiceID, Name: v.Name, Gender: v.Labels["gender"], Language: v.Labels["accent"], Description: v.Labels["description"]})
	}
	return out, nil
}

// ---- Deepgram Aura -------------------------------------------------------------

type deepgram struct{ c Config }

func (p *deepgram) Synthesize(ctx context.Context, r Request) (Audio, error) {
	model := r.Voice
	if model == "" {
		model = "aura-2-thalia-en"
	}
	q := url.Values{"model": {model}, "encoding": {"linear16"}, "sample_rate": {"24000"}, "container": {"none"}}
	if r.Speed != 0 && r.Speed != 1 {
		q.Set("speed", strconv.FormatFloat(clamp(r.Speed, 0.7, 1.5), 'f', 2, 64))
	}
	data, err := doJSON(ctx, "POST", p.c.BaseURL+"/v1/speak?"+q.Encode(),
		map[string]string{"Authorization": "Token " + p.c.APIKey}, map[string]string{"text": StripTags(r.Text)})
	if err != nil {
		return Audio{}, err
	}
	return Audio{Data: data, RawRate: 24000}, nil
}

func (p *deepgram) Voices(ctx context.Context) ([]Voice, error) {
	data, err := doJSON(ctx, "GET", p.c.BaseURL+"/v1/models", map[string]string{"Authorization": "Token " + p.c.APIKey}, nil)
	if err == nil {
		var resp struct {
			TTS []struct {
				Name          string   `json:"name"`
				CanonicalName string   `json:"canonical_name"`
				Languages     []string `json:"languages"`
				Metadata      struct {
					Accent string   `json:"accent"`
					Tags   []string `json:"tags"`
				} `json:"metadata"`
			} `json:"tts"`
		}
		if json.Unmarshal(data, &resp) == nil && len(resp.TTS) > 0 {
			out := make([]Voice, 0, len(resp.TTS))
			for _, m := range resp.TTS {
				v := Voice{ID: m.CanonicalName, Name: m.Name, Description: strings.Join(m.Metadata.Tags, ", ")}
				if len(m.Languages) > 0 {
					v.Language = m.Languages[0]
				}
				out = append(out, v)
			}
			sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
			return out, nil
		}
	}
	return staticVoices("aura-2-thalia-en", "aura-2-andromeda-en", "aura-2-helena-en", "aura-2-apollo-en",
		"aura-2-arcas-en", "aura-2-aries-en", "aura-2-asteria-en", "aura-2-athena-en", "aura-2-hera-en",
		"aura-2-luna-en", "aura-2-orion-en", "aura-2-zeus-en"), nil
}

// ---- Google Cloud --------------------------------------------------------------

type google struct{ c Config }

func langFromVoice(voice, def string) string {
	parts := strings.Split(voice, "-")
	if len(parts) >= 2 {
		return parts[0] + "-" + parts[1]
	}
	return def
}

func (p *google) Synthesize(ctx context.Context, r Request) (Audio, error) {
	audioCfg := map[string]any{"audioEncoding": "LINEAR16", "sampleRateHertz": 24000}
	if r.Speed != 0 && r.Speed != 1 {
		audioCfg["speakingRate"] = clamp(r.Speed, 0.25, 4)
	}
	body := map[string]any{
		"input":       map[string]string{"text": StripTags(r.Text)},
		"voice":       map[string]string{"languageCode": langFromVoice(r.Voice, "en-US"), "name": r.Voice},
		"audioConfig": audioCfg,
	}
	data, err := doJSON(ctx, "POST", p.c.BaseURL+"/v1/text:synthesize?key="+url.QueryEscape(p.c.APIKey), nil, body)
	if err != nil {
		return Audio{}, err
	}
	var resp struct {
		AudioContent string `json:"audioContent"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return Audio{}, err
	}
	wav, err := base64.StdEncoding.DecodeString(resp.AudioContent)
	return Audio{Data: wav}, err
}

func (p *google) Voices(ctx context.Context) ([]Voice, error) {
	data, err := doJSON(ctx, "GET", p.c.BaseURL+"/v1/voices?key="+url.QueryEscape(p.c.APIKey), nil, nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Voices []struct {
			Name          string   `json:"name"`
			LanguageCodes []string `json:"languageCodes"`
			SsmlGender    string   `json:"ssmlGender"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(resp.Voices))
	for _, v := range resp.Voices {
		lang := ""
		if len(v.LanguageCodes) > 0 {
			lang = v.LanguageCodes[0]
		}
		out = append(out, Voice{ID: v.Name, Name: v.Name, Language: lang, Gender: strings.ToLower(v.SsmlGender)})
	}
	return out, nil
}

// ---- Azure AI Speech -------------------------------------------------------------

type azure struct{ c Config }

func (p *azure) base() string {
	if p.c.BaseURL != "" {
		return p.c.BaseURL
	}
	region := p.c.Options["region"]
	if region == "" {
		region = "eastus"
	}
	return "https://" + region + ".tts.speech.microsoft.com"
}

func (p *azure) Synthesize(ctx context.Context, r Request) (Audio, error) {
	text := html.EscapeString(StripTags(r.Text))
	if r.Speed != 0 && r.Speed != 1 {
		text = fmt.Sprintf(`<prosody rate="%+.0f%%">%s</prosody>`, (clamp(r.Speed, 0.5, 2)-1)*100, text)
	}
	ssml := fmt.Sprintf(`<speak version="1.0" xmlns="http://www.w3.org/2001/10/synthesis" xml:lang="%s"><voice name="%s">%s</voice></speak>`,
		langFromVoice(r.Voice, "en-US"), html.EscapeString(r.Voice), text)
	data, err := doJSON(ctx, "POST", p.base()+"/cognitiveservices/v1", map[string]string{
		"Ocp-Apim-Subscription-Key": p.c.APIKey,
		"Content-Type":              "application/ssml+xml",
		"X-Microsoft-OutputFormat":  "raw-24khz-16bit-mono-pcm",
		"User-Agent":                "recording-manager",
	}, ssml)
	if err != nil {
		return Audio{}, err
	}
	return Audio{Data: data, RawRate: 24000}, nil
}

func (p *azure) Voices(ctx context.Context) ([]Voice, error) {
	data, err := doJSON(ctx, "GET", p.base()+"/cognitiveservices/voices/list", map[string]string{"Ocp-Apim-Subscription-Key": p.c.APIKey}, nil)
	if err != nil {
		return nil, err
	}
	var resp []struct {
		ShortName, DisplayName, Locale, Gender string
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(resp))
	for _, v := range resp {
		out = append(out, Voice{ID: v.ShortName, Name: v.DisplayName, Language: v.Locale, Gender: strings.ToLower(v.Gender)})
	}
	return out, nil
}

// ---- espeak-ng (local) -------------------------------------------------------------

type espeak struct{ c Config }

func (p *espeak) Synthesize(ctx context.Context, r Request) (Audio, error) {
	bin := p.c.Espeak
	if bin == "" {
		bin = "espeak-ng"
	}
	voice := r.Voice
	if voice == "" {
		voice = "en-us"
	}
	speed := r.Speed
	if speed == 0 {
		speed = 1
	}
	cmd := exec.CommandContext(ctx, bin, "-v", voice, "-s", strconv.Itoa(int(165*speed)), "--stdout")
	cmd.Stdin = strings.NewReader(StripTags(r.Text))
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return Audio{}, fmt.Errorf("espeak-ng: %v %s", err, errb.String())
	}
	return Audio{Data: out.Bytes()}, nil
}

func (p *espeak) Voices(context.Context) ([]Voice, error) {
	return staticVoices("en-us", "en-us+f3", "en-us+m3", "en-gb", "en-gb+f3", "en-gb-scotland", "en-029", "en", "es", "fr", "de"), nil
}

// ---- Test tone ---------------------------------------------------------------------

type tone struct{}

func (tone) Synthesize(_ context.Context, r Request) (Audio, error) {
	words := len(strings.Fields(r.Text))
	speed := r.Speed
	if speed <= 0 {
		speed = 1
	}
	ms := int(float64(max(400, words*330)) / speed)
	n := ms * 24
	pcm := make([]byte, n*2)
	fade := 24 * 20
	for i := 0; i < n; i++ {
		env := 1.0
		if i < fade {
			env = float64(i) / float64(fade)
		} else if n-i < fade {
			env = float64(n-i) / float64(fade)
		}
		v := int16(6000 * env * math.Sin(2*math.Pi*440*float64(i)/24000))
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
	}
	return Audio{Data: pcm, RawRate: 24000}, nil
}

func (tone) Voices(context.Context) ([]Voice, error) { return staticVoices("440hz"), nil }

// ---- Murf --------------------------------------------------------------------

type murf struct{ c Config }

func (p *murf) Synthesize(ctx context.Context, r Request) (Audio, error) {
	body := map[string]any{
		"text": r.Text, "voiceId": r.Voice, "model": p.c.Model,
		"format": "WAV", "sampleRate": 24000, "channelType": "MONO",
	}
	if r.Speed != 0 && r.Speed != 1 {
		// Murf's rate is a percentage change, -50..50.
		body["rate"] = int(clamp((r.Speed-1)*100, -50, 50))
	}
	style := p.c.Options["style"]
	// Murf styles are names ("Conversational", "Promo"); free-text delivery notes are not.
	if s := strings.TrimSpace(r.Instructions); s != "" && len(strings.Fields(s)) <= 2 && !strings.ContainsAny(s, ",.") {
		style = s
	}
	if style != "" {
		body["style"] = style
	}
	if l := p.c.Options["locale"]; l != "" {
		body["locale"] = l
	}
	data, err := doJSON(ctx, "POST", p.c.BaseURL+"/v1/speech/stream", map[string]string{"api-key": p.c.APIKey}, body)
	if err != nil {
		return Audio{}, err
	}
	return Audio{Data: data}, nil
}

func (p *murf) Voices(ctx context.Context) ([]Voice, error) {
	data, err := doJSON(ctx, "GET", p.c.BaseURL+"/v1/speech/voices?model="+url.QueryEscape(p.c.Model), map[string]string{"api-key": p.c.APIKey}, nil)
	if err != nil {
		return nil, err
	}
	var resp []struct {
		VoiceID     string `json:"voiceId"`
		DisplayName string `json:"displayName"`
		Locale      string `json:"locale"`
		Gender      string `json:"gender"`
		Description string `json:"description"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := make([]Voice, 0, len(resp))
	for _, v := range resp {
		out = append(out, Voice{ID: v.VoiceID, Name: v.DisplayName, Language: v.Locale, Gender: v.Gender, Description: v.Description})
	}
	return out, nil
}
