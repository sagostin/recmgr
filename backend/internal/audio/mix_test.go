package audio

import (
	"encoding/binary"
	"math"
	"testing"
)

func rms(pcm []byte, fromMs, toMs int) float64 {
	a, b := fromMs*SampleRate/1000, toMs*SampleRate/1000
	sum := 0.0
	for i := a; i < b; i++ {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
		sum += v * v
	}
	return math.Sqrt(sum / float64(b-a))
}

func TestDuckEnvelope(t *testing.T) {
	d := Duck{Db: 20, AttackMs: 100, ReleaseMs: 200, HoldMs: 0}
	// The 250ms gap is shorter than attack+release, so the dips merge.
	pts := DuckEnvelope([]Interval{{1000, 2000}, {2250, 3000}, {5000, 6000}}, d)
	if len(pts) != 8 {
		t.Fatalf("points %v", pts)
	}
	for ms, want := range map[float64]float64{0: 1, 900: 1, 950: (1 + 0.1) / 2, 1500: 0.1, 2100: 0.1, 3100: (1 + 0.1) / 2, 4000: 1, 5500: 0.1} {
		if got := GainAt(pts, ms); math.Abs(got-want) > 0.01 {
			t.Errorf("gain at %vms = %.3f, want %.3f", ms, got, want)
		}
	}
	if DuckEnvelope(nil, d) != nil || DuckEnvelope([]Interval{{0, 10}}, Duck{}) != nil {
		t.Error("no voice or no ducking should give no envelope")
	}
}

func TestMixDucksAndLoops(t *testing.T) {
	voice := append(append(Silence(1000), tone(1000, 8000)...), Silence(1000)...) // speech 1–2s
	music := tone(700, 8000)
	l := Layer{PCM: music, LengthMs: 3000, Loop: true, Gain: 1,
		Envelope: DuckEnvelope([]Interval{{1000, 2000}}, Duck{Db: 20, AttackMs: 100, ReleaseMs: 100})}
	out := Mix(voice, []Layer{l})
	if DurationMs(out) != 3000 {
		t.Fatalf("mix is %dms", DurationMs(out))
	}
	// Before the voice the music plays at full level; during it, the music is
	// 20 dB down under the voice; after it, the loop still fills the track.
	before, after := rms(out, 100, 800), rms(out, 2300, 2900)
	if before < 7000 || after < 7000 {
		t.Fatalf("music level before %.0f after %.0f", before, after)
	}
	under := rms(out, 1200, 1800)
	if under > 8000*1.15 || under < 8000*0.95 {
		t.Fatalf("voice with ducked music = %.0f", under)
	}
	// A loud layer is limited, never wrapped round.
	loud := Mix(tone(100, 30000), []Layer{{PCM: tone(100, 30000), LengthMs: 100, Gain: 1}})
	for i := 0; i < len(loud); i += 2 {
		if v := int16(binary.LittleEndian.Uint16(loud[i:])); v > 0 && v < 1000 && i%4 == 0 {
			t.Fatalf("sample %d wrapped to %d", i/2, v)
		}
	}
}

func TestShapeFadesAndTrim(t *testing.T) {
	l := Layer{PCM: tone(1000, 10000), TrimStartMs: 200, LengthMs: 2000, FadeInMs: 100, FadeOutMs: 100}
	s := l.Shape(false)
	if len(s) != 2000*SampleRate/1000 {
		t.Fatalf("length %d", len(s))
	}
	if s[0] != 0 {
		t.Fatalf("fade in starts at %v", s[0])
	}
	// Not looping: after the 800ms left in the file it is silent.
	if s[900*SampleRate/1000] != 0 || s[500*SampleRate/1000] == 0 {
		t.Fatal("trimmed, unlooped layer should stop when the file ends")
	}
}

// A looping layer shaped in two pieces is the same audio as in one.
func TestShapePhaseContinuesLoop(t *testing.T) {
	l := Layer{PCM: tone(700, 9000), TrimStartMs: 100, LengthMs: 2000, Loop: true}
	whole := l.Shape(false)
	a, b := l, l
	a.LengthMs = 850
	b.LengthMs, b.PhaseMs = 1150, 850
	joined := append(a.Shape(false), b.Shape(false)...)
	if len(joined) != len(whole) {
		t.Fatalf("lengths %d and %d", len(joined), len(whole))
	}
	for i := range whole {
		if joined[i] != whole[i] {
			t.Fatalf("sample %d: %v, want %v", i, joined[i], whole[i])
		}
	}
}
