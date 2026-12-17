package audio

import (
	"encoding/binary"
	"testing"
)

func tone(ms int, amp int16) []byte {
	b := make([]byte, ms*SampleRate/1000*2)
	for i := 0; i < len(b); i += 2 {
		v := amp
		if (i/2)%2 == 1 {
			v = -amp
		}
		binary.LittleEndian.PutUint16(b[i:], uint16(v))
	}
	return b
}

func TestTrimAndAssemble(t *testing.T) {
	clip := append(append(Silence(500), tone(200, 8000)...), Silence(500)...)
	trimmed := Trim(clip)
	if d := DurationMs(trimmed); d < 200 || d > 300 {
		t.Fatalf("trimmed duration %dms", d)
	}
	out := Assemble([]Piece{{PCM: clip}, {PCM: clip}, {Pause: true, PauseMs: 1000}, {PCM: clip}}, 250, true)
	got := DurationMs(out)
	want := DurationMs(trimmed)*3 + 250 + 1000
	if got < want-2 || got > want+2 {
		t.Fatalf("assembled %dms, want ~%dms", got, want)
	}
	if w := WAV(out); len(w) != len(out)+44 || string(w[:4]) != "RIFF" {
		t.Fatal("bad wav header")
	}
}

func TestLayoutMatchesAssemble(t *testing.T) {
	clip := append(append(Silence(300), tone(400, 8000)...), Silence(300)...)
	pieces := []Piece{{PCM: clip}, {PCM: clip}, {Pause: true, PauseMs: 750}, {PCM: clip}, {EstMs: 1200}}
	spans := Layout(pieces, 200, true)
	kinds := ""
	for _, s := range spans {
		kinds += s.Kind[:1]
	}
	if kinds != "sgspsgs" {
		t.Fatalf("span kinds %q", kinds)
	}
	// Up to the unrecorded piece, the layout must end where the assembled audio ends.
	out := Assemble(pieces[:4], 200, true)
	last := spans[4]
	if end := last.StartMs + last.DurMs; end != DurationMs(out) {
		t.Fatalf("layout ends at %dms, assembled audio is %dms", end, DurationMs(out))
	}
	if spans[6].DurMs != 1200 || spans[6].PCM != nil {
		t.Fatalf("estimated piece %+v", spans[6])
	}
	for i := 1; i < len(spans); i++ {
		if spans[i].StartMs != spans[i-1].StartMs+spans[i-1].DurMs {
			t.Fatalf("span %d starts at %d, previous ends at %d", i, spans[i].StartMs, spans[i-1].StartMs+spans[i-1].DurMs)
		}
	}
}

func TestPeaks(t *testing.T) {
	p := Peaks(append(Silence(100), tone(100, 16384)...), 50)
	if len(p) != 4 || p[0] != 0 || p[1] != 0 || p[2] != 50 || p[3] != 50 {
		t.Fatalf("peaks %v", p)
	}
}

func TestCutAndRaw(t *testing.T) {
	clip := append(append(Silence(300), tone(1000, 8000)...), Silence(300)...)
	if d := DurationMs(Cut(clip, 200, 300)); d != 1100 {
		t.Fatalf("cut to %dms", d)
	}
	if d := DurationMs(Cut(clip, 5000, 5000)); d != MinCutMs {
		t.Fatalf("over-cut left %dms", d)
	}
	spans := Layout([]Piece{{PCM: clip, Raw: true, CutStartMs: 100}, {PCM: clip, CutEndMs: 500}}, 0, true)
	if spans[0].SourceMs != 1600 || spans[0].DurMs != 1500 {
		t.Fatalf("raw clip span %+v", spans[0].SourceMs)
	}
	if spans[1].SourceMs < 1000 || spans[1].SourceMs > 1100 || spans[1].DurMs != spans[1].SourceMs-500 {
		t.Fatalf("trimmed speech span source %d dur %d", spans[1].SourceMs, spans[1].DurMs)
	}
}
