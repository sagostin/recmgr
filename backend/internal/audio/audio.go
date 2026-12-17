// Package audio handles PCM conversion, assembly and export.
// Internally everything is mono signed 16-bit little-endian PCM at 24 kHz.
package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

const SampleRate = 24000

// FFmpeg wraps the ffmpeg binary.
type FFmpeg struct{ Bin string }

// Decode converts any container/codec ffmpeg understands into internal PCM.
// If rawRate > 0 the input is already raw s16le mono at that rate.
func (f FFmpeg) Decode(ctx context.Context, data []byte, rawRate int) ([]byte, error) {
	if rawRate == SampleRate {
		return data, nil
	}
	args := []string{"-hide_banner", "-loglevel", "error"}
	if rawRate > 0 {
		args = append(args, "-f", "s16le", "-ar", strconv.Itoa(rawRate), "-ac", "1")
	}
	args = append(args, "-i", "pipe:0", "-f", "s16le", "-acodec", "pcm_s16le", "-ac", "1", "-ar", strconv.Itoa(SampleRate), "pipe:1")
	return f.run(ctx, data, args...)
}

func (f FFmpeg) run(ctx context.Context, in []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, f.Bin, args...)
	cmd.Stdin = bytes.NewReader(in)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, bytes.TrimSpace(errb.Bytes()))
	}
	return out.Bytes(), nil
}

type Format struct {
	ID, Label, Ext, ContentType string
	Codec                       string
	Rate                        int
}

// Formats are the export targets offered in the UI.
var Formats = []Format{
	{ID: "wav8k", Label: "WAV 8 kHz 16-bit (telephony)", Ext: "wav", ContentType: "audio/wav", Codec: "pcm_s16le", Rate: 8000},
	{ID: "ulaw", Label: "WAV 8 kHz µ-law (G.711u)", Ext: "wav", ContentType: "audio/wav", Codec: "pcm_mulaw", Rate: 8000},
	{ID: "alaw", Label: "WAV 8 kHz A-law (G.711a)", Ext: "wav", ContentType: "audio/wav", Codec: "pcm_alaw", Rate: 8000},
	{ID: "wav16k", Label: "WAV 16 kHz 16-bit", Ext: "wav", ContentType: "audio/wav", Codec: "pcm_s16le", Rate: 16000},
	{ID: "wav", Label: "WAV 24 kHz 16-bit (source)", Ext: "wav", ContentType: "audio/wav", Codec: "pcm_s16le", Rate: 24000},
	{ID: "mp3", Label: "MP3 128 kbps", Ext: "mp3", ContentType: "audio/mpeg", Codec: "libmp3lame", Rate: 44100},
}

func FormatByID(id string) (Format, bool) {
	for _, f := range Formats {
		if f.ID == id {
			return f, true
		}
	}
	return Format{}, false
}

// Export encodes PCM into the target format, optionally loudness-normalised.
// Writes to a temp file so WAV headers carry real sizes (some PBXs reject streamed WAVs).
func (f FFmpeg) Export(ctx context.Context, pcm []byte, fm Format, normalize bool) ([]byte, error) {
	tmp, err := os.CreateTemp("", "export-*."+fm.Ext)
	if err != nil {
		return nil, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	args := []string{"-hide_banner", "-loglevel", "error", "-y",
		"-f", "s16le", "-ar", strconv.Itoa(SampleRate), "-ac", "1", "-i", "pipe:0"}
	if normalize {
		args = append(args, "-af", "loudnorm=I=-16:TP=-1.5:LRA=11")
	}
	args = append(args, "-ac", "1", "-ar", strconv.Itoa(fm.Rate), "-c:a", fm.Codec)
	if fm.Codec == "libmp3lame" {
		args = append(args, "-b:a", "128k")
	}
	args = append(args, tmp.Name())
	if _, err := f.run(ctx, pcm, args...); err != nil {
		return nil, err
	}
	return os.ReadFile(tmp.Name())
}

// WAV wraps PCM in a RIFF header (no ffmpeg needed; used for previews).
func WAV(pcm []byte) []byte {
	var b bytes.Buffer
	b.Grow(44 + len(pcm))
	w := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	b.WriteString("RIFF")
	w(uint32(36 + len(pcm)))
	b.WriteString("WAVEfmt ")
	w(uint32(16))
	w(uint16(1)) // PCM
	w(uint16(1)) // mono
	w(uint32(SampleRate))
	w(uint32(SampleRate * 2))
	w(uint16(2))
	w(uint16(16))
	b.WriteString("data")
	w(uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}

func Silence(ms int) []byte {
	return make([]byte, ms*SampleRate/1000*2)
}

func DurationMs(pcm []byte) int {
	return len(pcm) / 2 * 1000 / SampleRate
}

// Trim removes leading/trailing near-silence, keeping a short pad so words aren't clipped.
func Trim(pcm []byte) []byte {
	const threshold = 500 // ~ -36 dBFS
	pad := 40 * SampleRate / 1000 * 2
	n := len(pcm) / 2
	sample := func(i int) int {
		v := int(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
		if v < 0 {
			return -v
		}
		return v
	}
	start, end := 0, n
	for start < n && sample(start) < threshold {
		start++
	}
	for end > start && sample(end-1) < threshold {
		end--
	}
	if start >= end {
		return pcm
	}
	s, e := start*2-pad, end*2+pad
	if s < 0 {
		s = 0
	}
	if e > len(pcm) {
		e = len(pcm)
	}
	return pcm[s:e]
}

// Piece is one element of an assembled greeting: either audio (speech or a
// clip) or a pause. EstMs stands in for speech that has no recording yet;
// Layout uses it to place the piece, Assemble ignores it.
type Piece struct {
	PCM     []byte
	PauseMs int
	Pause   bool
	EstMs   int
	// Raw audio (an imported clip) is never silence-trimmed.
	Raw bool
	// CutStartMs and CutEndMs remove audio from either end, after silence trimming.
	CutStartMs, CutEndMs int
}

// MinCutMs is the least audio a cut leaves.
const MinCutMs = 50

// Cut removes startMs from the front and endMs from the back of pcm, always
// leaving at least MinCutMs (or all of it, when it is shorter than that).
func Cut(pcm []byte, startMs, endMs int) []byte {
	n := len(pcm) / 2
	keep := min(n, MinCutMs*SampleRate/1000)
	s := min(max(0, startMs*SampleRate/1000), n-keep)
	e := min(max(0, endMs*SampleRate/1000), n-keep-s)
	return pcm[s*2 : (n-e)*2]
}

const (
	SpanSpeech = "speech"
	SpanPause  = "pause"
	SpanGap    = "gap"
)

// Span is where one stretch of audio lands in the assembled greeting.
// Piece is the index into the pieces given to Layout, or -1 for a gap.
type Span struct {
	Piece   int
	Kind    string
	StartMs int
	DurMs   int
	// PCM is the audio as it is joined in (trimmed and cut).
	PCM []byte
	// SourceMs is the audio's length before the cuts: what a cut can reach.
	SourceMs int
}

// walk visits the assembled greeting in order: every pause, gap and speech
// piece with its length in samples. Assemble and Layout share it so the
// timeline shown in the UI is exactly what gets exported.
func walk(pieces []Piece, gapMs int, trim bool, visit func(i int, kind string, pcm []byte, samples, sourceSamples int)) {
	prevSpeech := false
	for i, p := range pieces {
		if p.Pause {
			n := p.PauseMs * SampleRate / 1000
			visit(i, SpanPause, nil, n, n)
			prevSpeech = false
			continue
		}
		if prevSpeech && gapMs > 0 {
			n := gapMs * SampleRate / 1000
			visit(-1, SpanGap, nil, n, n)
		}
		pcm := p.PCM
		if pcm == nil {
			n := p.EstMs * SampleRate / 1000
			visit(i, SpanSpeech, nil, n, n)
		} else {
			if trim && !p.Raw {
				pcm = Trim(pcm)
			}
			source := len(pcm) / 2
			pcm = Cut(pcm, p.CutStartMs, p.CutEndMs)
			visit(i, SpanSpeech, pcm, len(pcm)/2, source)
		}
		prevSpeech = true
	}
}

// Assemble joins pieces. Consecutive speech pieces get gapMs of silence between them.
func Assemble(pieces []Piece, gapMs int, trim bool) []byte {
	var out bytes.Buffer
	walk(pieces, gapMs, trim, func(_ int, kind string, pcm []byte, samples, _ int) {
		if kind == SpanSpeech && pcm != nil {
			out.Write(pcm)
		} else {
			out.Write(make([]byte, samples*2))
		}
	})
	return out.Bytes()
}

// Layout places every piece on the assembled timeline, as Assemble would join it.
func Layout(pieces []Piece, gapMs int, trim bool) []Span {
	var spans []Span
	at := 0 // samples
	ms := func(n int) int { return n * 1000 / SampleRate }
	walk(pieces, gapMs, trim, func(i int, kind string, pcm []byte, samples, source int) {
		spans = append(spans, Span{Piece: i, Kind: kind, StartMs: ms(at), DurMs: ms(at+samples) - ms(at), PCM: pcm, SourceMs: ms(source)})
		at += samples
	})
	return spans
}

// Peaks reduces PCM to one loudness value (0–100, peak amplitude) per bucketMs,
// enough to draw a waveform.
func Peaks(pcm []byte, bucketMs int) []int {
	per := bucketMs * SampleRate / 1000
	n := len(pcm) / 2
	if per <= 0 || n == 0 {
		return nil
	}
	out := make([]int, 0, n/per+1)
	for start := 0; start < n; start += per {
		end := min(start+per, n)
		peak := 0
		for i := start; i < end; i++ {
			v := int(int16(binary.LittleEndian.Uint16(pcm[i*2:])))
			if v < 0 {
				v = -v
			}
			peak = max(peak, v)
		}
		out = append(out, (peak*100+16383)/32768)
	}
	return out
}
