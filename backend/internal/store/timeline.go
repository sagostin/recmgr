package store

import (
	"context"
	"math"
	"strings"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// PeakBucketMs is how much audio each waveform value in a timeline covers.
const PeakBucketMs = 20

// TimelineClip is one stretch of the rendered greeting: a recorded or not yet
// recorded block, an explicit pause, or the gap the settings add between blocks.
type TimelineClip struct {
	Kind         string `json:"kind"` // speech | clip | pause | gap
	BlockID      string `json:"block_id,omitempty"`
	SectionIndex int    `json:"section_index"`
	Text         string `json:"text,omitempty"`
	State        string `json:"state,omitempty"`
	StartMs      int    `json:"start_ms"`
	DurationMs   int    `json:"duration_ms"`
	// Estimated is set for speech with no recording yet: its length is guessed
	// from the word count and speed.
	Estimated bool  `json:"estimated,omitempty"`
	Peaks     []int `json:"peaks,omitempty"`
	// Cuts, and the length before them, for the trim handles.
	TrimStartMs int    `json:"trim_start_ms"`
	TrimEndMs   int    `json:"trim_end_ms"`
	SourceMs    int    `json:"source_ms"`
	FileID      string `json:"file_id,omitempty"` // clips
	TakeID      string `json:"take_id,omitempty"` // speech: the recording in use
	Error       string `json:"error,omitempty"`
}

type TimelineSection struct {
	Index      int    `json:"index"`
	Title      string `json:"title"`
	StartMs    int    `json:"start_ms"`
	DurationMs int    `json:"duration_ms"`
}

// Timeline is the greeting laid out the way the full export joins it, with
// trimming and gaps applied.
type Timeline struct {
	DurationMs int               `json:"duration_ms"`
	Complete   bool              `json:"complete"` // every block has a recording, so it plays as laid out
	PeakMs     int               `json:"peak_ms"`
	Settings   models.Settings   `json:"settings"`
	Sections   []TimelineSection `json:"sections"`
	Clips      []TimelineClip    `json:"clips"`
	Layers     []TimelineLayer   `json:"layers"`
	LeadInMs   int               `json:"lead_in_ms"`
	TailMs     int               `json:"tail_ms"`
}

// TimelineLayer is a track under the voice as it plays in the mix.
type TimelineLayer struct {
	models.Layer
	Name       string `json:"name"`
	StartMs    int    `json:"start_ms"`
	DurationMs int    `json:"duration_ms"`
	SourceMs   int    `json:"source_ms"`    // the file's length
	PlayTrimMs int    `json:"play_trim_ms"` // file skipped, including any start before the greeting
	// Peaks is the track's waveform at its volume, before ducking; Gain is the
	// ducking and fades (0–1) for each peak, so the drawn dips match the mix.
	Peaks []int     `json:"peaks"`
	Gain  []float64 `json:"gain"`
}

// Timeline lays out the whole greeting. Blocks without a recording are placed
// with an estimated length so the timing can be judged before generating.
func (s *Store) Timeline(ctx context.Context, greetingID string) (*Timeline, error) {
	v, err := s.GreetingView(ctx, greetingID)
	if err != nil {
		return nil, err
	}
	var blocks []BlockView
	var raw []models.Block
	for _, sec := range v.Sections {
		for _, b := range sec.Blocks {
			blocks = append(blocks, b)
			raw = append(raw, b.Block)
		}
	}
	pcm, _, err := s.blockAudio(ctx, greetingID, raw)
	if err != nil {
		return nil, err
	}

	st := v.Settings.V
	t := &Timeline{Complete: true, PeakMs: PeakBucketMs, Settings: st, Sections: []TimelineSection{}, Clips: []TimelineClip{}}
	pieces := make([]audio.Piece, len(blocks))
	for i, b := range blocks {
		p := piece(b.Block, pcm[b.ID])
		if b.Kind != script.KindPause && p.PCM == nil {
			t.Complete = false
			p.EstMs = estimateSpeechMs(b.Spec.Text, b.Spec.Speed)
			if b.Kind == script.KindClip {
				p.EstMs = 1000 // a clip whose file is gone
			}
		}
		pieces[i] = p
	}

	spans := audio.Layout(pieces, st.GapMs, st.TrimSilence)
	lead := max(0, st.LeadInMs)
	t.LeadInMs, t.TailMs, t.Layers = lead, max(0, st.TailMs), []TimelineLayer{}
	for _, sp := range spans {
		c := TimelineClip{Kind: sp.Kind, StartMs: lead + sp.StartMs, DurationMs: sp.DurMs}
		if sp.Piece >= 0 {
			b := blocks[sp.Piece]
			c.BlockID, c.SectionIndex, c.State = b.ID, b.SectionIndex, b.State
			if sp.Kind == audio.SpanSpeech {
				c.Kind, c.Text, c.Error = b.Kind, b.Text, b.LastError
				c.Estimated = sp.PCM == nil
				c.Peaks = audio.Peaks(sp.PCM, PeakBucketMs)
				c.TrimStartMs, c.TrimEndMs, c.SourceMs, c.FileID = b.TrimStartMs, b.TrimEndMs, sp.SourceMs, b.FileID
				if b.Kind == script.KindSpeech && b.CurrentTakeID != nil {
					c.TakeID = *b.CurrentTakeID
				}
			}
		} else if n := len(t.Clips); n > 0 {
			// A gap between two sections goes to the earlier one.
			c.SectionIndex = t.Clips[n-1].SectionIndex
		}
		t.Clips = append(t.Clips, c)
		if n := len(t.Sections); n == 0 || t.Sections[n-1].Index != c.SectionIndex {
			title := ""
			if c.BlockID != "" {
				title = blocks[sp.Piece].SectionTitle
			}
			t.Sections = append(t.Sections, TimelineSection{Index: c.SectionIndex, Title: title, StartMs: c.StartMs})
		}
		sec := &t.Sections[len(t.Sections)-1]
		sec.DurationMs = c.StartMs + c.DurationMs - sec.StartMs
		t.DurationMs = c.StartMs + c.DurationMs
	}
	t.DurationMs += t.TailMs
	if len(spans) == 0 {
		t.DurationMs = 0
	}

	layers, err := s.layers(s.db.WithContext(ctx), greetingID)
	if err != nil {
		return nil, err
	}
	placed, total, err := s.placeLayers(ctx, &v.Greeting, layers, raw, spans)
	if err != nil {
		return nil, err
	}
	if len(placed) > 0 {
		t.DurationMs = max(t.DurationMs, total)
	}
	for _, p := range placed {
		tl := TimelineLayer{Layer: p.Layer, Name: p.Name, StartMs: p.StartMs, DurationMs: p.LengthMs, SourceMs: p.SourceMs, PlayTrimMs: p.TrimMs}
		m := p.mix()
		// Peaks show the level before ducking and fades; Gain carries those.
		tl.Peaks = audio.PeaksOf(unfaded(m), m.Gain, PeakBucketMs)
		tl.Gain = make([]float64, len(tl.Peaks))
		for i := range tl.Gain {
			ms := i*PeakBucketMs + PeakBucketMs/2
			g := audio.GainAt(p.Envelope, float64(p.StartMs+ms))
			if p.FadeInMs > 0 && ms < p.FadeInMs {
				g *= float64(ms) / float64(p.FadeInMs)
			}
			if rest := p.LengthMs - ms; p.FadeOutMs > 0 && rest < p.FadeOutMs {
				g *= max(0, float64(rest)) / float64(p.FadeOutMs)
			}
			tl.Gain[i] = math.Round(g*1000) / 1000
		}
		t.Layers = append(t.Layers, tl)
	}
	if len(blocks) == 0 {
		t.Complete = false
	}
	return t, nil
}

// estimateSpeechMs guesses how long text takes to say: about 155 words a
// minute at speed 1, the pace of a calm phone greeting.
func estimateSpeechMs(text string, speed float64) int {
	if speed <= 0 {
		speed = 1
	}
	words := len(strings.Fields(text))
	if words == 0 {
		return 0
	}
	return int(float64(words) * 60000 / 155 / speed)
}

// unfaded is a layer's audio without its fades, to draw its level from.
func unfaded(l audio.Layer) []float64 {
	l.FadeInMs, l.FadeOutMs = 0, 0
	return l.Shape(false)
}
