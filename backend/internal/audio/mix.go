package audio

import (
	"encoding/binary"
	"math"
	"sort"
)

// ---- Layers: tracks mixed under the voice ----------------------------------------

// Interval is a stretch of time, in ms, when something is playing.
type Interval struct{ Start, End int }

// Duck says how a layer dips while something louder plays.
type Duck struct {
	Db        float64 // how far it drops, as a positive number of dB; 0 = no ducking
	AttackMs  int     // how long the dip takes; it starts this early, so the voice comes in over a lowered track
	ReleaseMs int     // how long it takes to come back up
	HoldMs    int     // gaps shorter than this (plus attack and release) stay ducked
}

// Point is a gain keyframe; between points the gain changes linearly.
type Point struct {
	Ms   int
	Gain float64
}

// DuckEnvelope turns the times something plays into gain keyframes for a
// layer: full volume, dipping by d.Db around each interval.
func DuckEnvelope(active []Interval, d Duck) []Point {
	if d.Db <= 0 || len(active) == 0 {
		return nil
	}
	iv := append([]Interval(nil), active...)
	sort.Slice(iv, func(i, j int) bool { return iv[i].Start < iv[j].Start })
	join := max(0, d.AttackMs) + max(0, d.ReleaseMs) + max(0, d.HoldMs)
	var merged []Interval
	for _, x := range iv {
		if x.End <= x.Start {
			continue
		}
		if n := len(merged); n > 0 && x.Start-merged[n-1].End < join {
			merged[n-1].End = max(merged[n-1].End, x.End)
			continue
		}
		merged = append(merged, x)
	}
	low := math.Pow(10, -d.Db/20)
	var pts []Point
	for _, x := range merged {
		pts = append(pts,
			Point{x.Start - max(1, d.AttackMs), 1},
			Point{x.Start, low},
			Point{x.End, low},
			Point{x.End + max(1, d.ReleaseMs), 1})
	}
	return pts
}

// GainAt reads an envelope at ms (1 outside it).
func GainAt(pts []Point, ms float64) float64 {
	if len(pts) == 0 || ms <= float64(pts[0].Ms) || ms >= float64(pts[len(pts)-1].Ms) {
		return 1
	}
	i := sort.Search(len(pts), func(i int) bool { return float64(pts[i].Ms) > ms })
	a, b := pts[i-1], pts[i]
	if b.Ms == a.Ms {
		return b.Gain
	}
	return a.Gain + (b.Gain-a.Gain)*(ms-float64(a.Ms))/float64(b.Ms-a.Ms)
}

// Layer is one track's audio, placed and shaped.
type Layer struct {
	PCM         []byte // the whole file
	StartMs     int    // where it starts in the mix
	TrimStartMs int    // skipped from the start of the file
	LengthMs    int    // how long it plays
	PhaseMs     int    // how far into its playing it already is, when this is a later part of a split layer
	Loop        bool   // repeat the file (from TrimStartMs) to fill LengthMs
	Gain        float64
	FadeInMs    int
	FadeOutMs   int
	Envelope    []Point // ducking, in mix time
}

const loopFadeMs = 8 // softens each loop seam

// Shape returns the layer's samples, length LengthMs, with fades and its
// envelope applied (envelope only when duck is true) but not its gain.
func (l Layer) Shape(duck bool) []float64 {
	src := len(l.PCM) / 2
	skip := min(max(0, l.TrimStartMs*SampleRate/1000), src)
	period := src - skip
	n := max(0, l.LengthMs*SampleRate/1000)
	out := make([]float64, n)
	if period <= 0 {
		return out
	}
	fin, fout := l.FadeInMs*SampleRate/1000, l.FadeOutMs*SampleRate/1000
	seam := loopFadeMs * SampleRate / 1000
	phase := max(0, l.PhaseMs*SampleRate/1000)
	looping := l.Loop && phase+n > period
	for j := 0; j < n; j++ {
		q := phase + j // samples since the layer first started
		p := q
		if l.Loop {
			p = q % period
		} else if q >= period {
			break
		}
		v := float64(int16(binary.LittleEndian.Uint16(l.PCM[(skip+p)*2:])))
		g := 1.0
		if fin > 0 && j < fin {
			g *= float64(j) / float64(fin)
		}
		if fout > 0 && n-j < fout {
			g *= float64(n-j) / float64(fout)
		}
		if looping && period > 2*seam {
			if q >= period && p < seam {
				g *= float64(p) / float64(seam)
			}
			if q+period-p < phase+n && period-p < seam {
				g *= float64(period-p) / float64(seam)
			}
		}
		if duck && len(l.Envelope) > 0 {
			g *= GainAt(l.Envelope, float64(l.StartMs)+float64(j)*1000/SampleRate)
		}
		out[j] = v * g
	}
	return out
}

// Mix lays the layers under voice and returns the result, as long as the
// longer of the two. Peaks over full scale are softly limited rather than clipped.
func Mix(voice []byte, layers []Layer) []byte {
	n := len(voice) / 2
	for _, l := range layers {
		n = max(n, (l.StartMs+l.LengthMs)*SampleRate/1000)
	}
	acc := make([]float64, n)
	for i := 0; i < len(voice)/2; i++ {
		acc[i] = float64(int16(binary.LittleEndian.Uint16(voice[i*2:])))
	}
	for _, l := range layers {
		at := l.StartMs * SampleRate / 1000
		for j, v := range l.Shape(true) {
			if k := at + j; k >= 0 && k < n {
				acc[k] += v * l.Gain
			}
		}
	}
	out := make([]byte, n*2)
	for i, v := range acc {
		binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(limit(v))))
	}
	return out
}

// limit passes samples under the knee as they are and bends louder ones
// smoothly towards full scale.
func limit(v float64) float64 {
	const full, knee = 32767.0, 0.85 * 32767.0
	a := math.Abs(v)
	if a <= knee {
		return v
	}
	r := full - knee
	return math.Copysign(knee+r*math.Tanh((a-knee)/r), v)
}

// PeaksOf is Peaks for float samples (as Shape returns), scaled by gain.
func PeaksOf(samples []float64, gain float64, bucketMs int) []int {
	per := bucketMs * SampleRate / 1000
	if per <= 0 || len(samples) == 0 {
		return nil
	}
	out := make([]int, 0, len(samples)/per+1)
	for start := 0; start < len(samples); start += per {
		peak := 0.0
		for _, v := range samples[start:min(start+per, len(samples))] {
			peak = max(peak, math.Abs(v*gain))
		}
		out = append(out, min(100, int(math.Round(peak*100/32768))))
	}
	return out
}

// DbToGain converts a volume in dB to a linear gain.
func DbToGain(db float64) float64 { return math.Pow(10, db/20) }

// Slice cuts fromMs–toMs out of pcm, fading fadeMs in and out at the cuts so
// a track running under it doesn't click.
func Slice(pcm []byte, fromMs, toMs, fadeMs int) []byte {
	n := len(pcm) / 2
	a := min(max(0, fromMs*SampleRate/1000), n)
	b := min(max(a, toMs*SampleRate/1000), n)
	out := append([]byte(nil), pcm[a*2:b*2]...)
	m, f := b-a, fadeMs*SampleRate/1000
	for i := 0; i < min(f, m/2); i++ {
		g := float64(i) / float64(f)
		for _, k := range []int{i, m - 1 - i} {
			v := float64(int16(binary.LittleEndian.Uint16(out[k*2:])))
			binary.LittleEndian.PutUint16(out[k*2:], uint16(int16(v*g)))
		}
	}
	return out
}
