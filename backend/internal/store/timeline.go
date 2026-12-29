package store

import (
	"context"
	"math"
	"slices"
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
	Splits     []TimelineSplit   `json:"splits"`
	Parts      []Part            `json:"parts"` // the files it exports to at its splits; one when there are none
}

// TimelineSplit is a split where it falls. Cuts is false for one that has
// ended up on top of another or past the end, and so does nothing.
type TimelineSplit struct {
	ID   string `json:"id"`
	AtMs int    `json:"at_ms"`
	Cuts bool   `json:"cuts"`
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

// arrangement is a greeting laid out in time: its voice, tracks and splits.
type arrangement struct {
	view   *GreetingView
	blocks []BlockView
	raw    []models.Block
	spans  []audio.Span
	lead   int
	total  int

	complete bool // every block has audio
	layers   []placedLayer
	splits   []models.Split
	splitAt  []int // where each of splits falls
	cuts     []int // and the ones that cut
}

// arrange lays out the whole greeting. Blocks without a recording are placed
// with an estimated length so the timing can be judged before generating.
func (s *Store) arrange(ctx context.Context, greetingID string) (*arrangement, error) {
	v, err := s.GreetingView(ctx, greetingID)
	if err != nil {
		return nil, err
	}
	a := &arrangement{view: v}
	for _, sec := range v.Sections {
		for _, b := range sec.Blocks {
			a.blocks = append(a.blocks, b)
			a.raw = append(a.raw, b.Block)
		}
	}
	pcm, _, err := s.blockAudio(ctx, greetingID, a.raw)
	if err != nil {
		return nil, err
	}
	a.complete = len(a.blocks) > 0
	pieces := make([]audio.Piece, len(a.blocks))
	for i, b := range a.blocks {
		p := piece(b.Block, pcm[b.ID])
		if b.Kind != script.KindPause && p.PCM == nil {
			a.complete = false
			p.EstMs = estimateSpeechMs(b.Spec.Text, b.Spec.Speed)
			if b.Kind == script.KindClip {
				p.EstMs = 1000 // a clip whose file is gone
			}
		}
		pieces[i] = p
	}
	st := v.Settings.V
	a.spans = audio.Layout(pieces, st.GapMs, st.TrimSilence)
	a.lead = max(0, st.LeadInMs)

	db := s.db.WithContext(ctx)
	layers, err := s.layers(db, greetingID)
	if err != nil {
		return nil, err
	}
	if a.splits, err = s.splits(db, greetingID); err != nil {
		return nil, err
	}
	a.splitAt = splitTimes(a.splits, a.raw, a.spans, a.lead)
	if a.layers, a.total, a.cuts, err = s.placeLayers(ctx, &v.Greeting, layers, a.splits, a.raw, a.spans); err != nil {
		return nil, err
	}
	if len(a.spans) == 0 && len(a.layers) == 0 {
		a.total = 0
	}
	return a, nil
}

// Timeline is the greeting's arrangement as the timeline tab draws it.
func (s *Store) Timeline(ctx context.Context, greetingID string) (*Timeline, error) {
	a, err := s.arrange(ctx, greetingID)
	if err != nil {
		return nil, err
	}
	st, blocks, spans, lead := a.view.Settings.V, a.blocks, a.spans, a.lead
	t := &Timeline{Complete: a.complete, DurationMs: a.total, PeakMs: PeakBucketMs, Settings: st, LeadInMs: lead, TailMs: max(0, st.TailMs),
		Sections: []TimelineSection{}, Clips: []TimelineClip{}, Layers: []TimelineLayer{}, Splits: []TimelineSplit{},
		Parts: partsOf(a.cuts, a.total, lead, a.raw, spans)}
	for i, x := range a.splits {
		t.Splits = append(t.Splits, TimelineSplit{ID: x.ID, AtMs: a.splitAt[i], Cuts: slices.Contains(a.cuts, a.splitAt[i])})
	}
	slices.SortStableFunc(t.Splits, func(x, y TimelineSplit) int { return x.AtMs - y.AtMs })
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
	}
	for _, p := range a.layers {
		tl := TimelineLayer{Layer: p.Layer, Name: p.Name, StartMs: p.StartMs, DurationMs: p.LengthMs, SourceMs: p.SourceMs, PlayTrimMs: p.TrimMs}
		// Peaks show the level before ducking and fades; Gain carries those.
		w := p.whole()
		tl.Peaks = audio.PeaksOf(w.Shape(false), w.Gain, PeakBucketMs)
		tl.Gain = make([]float64, len(tl.Peaks))
		for i := range tl.Gain {
			tl.Gain[i] = math.Round(p.gainAt(p.StartMs+i*PeakBucketMs+PeakBucketMs/2)*1000) / 1000
		}
		t.Layers = append(t.Layers, tl)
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
