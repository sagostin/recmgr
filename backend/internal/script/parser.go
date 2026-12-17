// Package script parses the greeting markup into sections and blocks.
//
// Markup:
//
//	# Section title          starts a new section
//	(blank line)             starts a new block
//	[break]                  splits a block mid-paragraph
//	[pause 1.5s] [pause 500ms] [pause]   silence (default 1s); aliases: wait, silence
//	[audio: Hold chime]      plays a kept audio file of the greeting; aliases: clip, sound
//	[voice: nova] [provider: elevenlabs] [speed: 0.9] [style: warm, upbeat]
//	                         per-block overrides; apply to the rest of the paragraph
//	{{company}}              variable, filled from the greeting's variables
//
// Any other [tag] is left in the text untouched so provider-specific cues
// (for example ElevenLabs audio tags like [laughs]) pass straight through.
package script

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	KindSpeech = "speech"
	KindPause  = "pause"
	KindClip   = "clip" // a kept audio file, named in Text

	DefaultPauseMs = 1000
	MaxPauseMs     = 30000
)

type Block struct {
	Kind     string   `json:"kind"`
	Text     string   `json:"text,omitempty"`
	PauseMs  int      `json:"pause_ms,omitempty"`
	Provider string   `json:"provider,omitempty"`
	Voice    string   `json:"voice,omitempty"`
	Speed    *float64 `json:"speed,omitempty"`
	Style    string   `json:"style,omitempty"`
}

type Section struct {
	Title  string  `json:"title"`
	Blocks []Block `json:"blocks"`
}

var (
	tagRe      = regexp.MustCompile(`\[\s*([A-Za-z_-]+)\s*(?:[:=]\s*|\s+)?([^\]]*)\]`)
	headingRe  = regexp.MustCompile(`^#{1,6}(?:\s+(.*))?$`)
	durationRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*(ms|msec|millis|s|sec|secs|second|seconds)?$`)
	spaceRe    = regexp.MustCompile(`\s+`)
)

type directives struct {
	provider, voice, style string
	speed                  *float64
}

func Parse(src string) []Section {
	var sections []Section
	var cur *Section
	var para []string

	ensure := func() {
		if cur == nil {
			sections = append(sections, Section{})
			cur = &sections[len(sections)-1]
		}
	}
	flush := func() {
		if len(para) == 0 {
			return
		}
		blocks := parseParagraph(strings.Join(para, " "))
		para = nil
		if len(blocks) == 0 {
			return
		}
		ensure()
		cur.Blocks = append(cur.Blocks, blocks...)
	}

	for _, raw := range strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if m := headingRe.FindStringSubmatch(line); m != nil {
			flush()
			sections = append(sections, Section{Title: strings.TrimSpace(m[1])})
			cur = &sections[len(sections)-1]
			continue
		}
		if line == "" {
			flush()
			continue
		}
		para = append(para, line)
	}
	flush()
	for i := range sections {
		if sections[i].Blocks == nil {
			sections[i].Blocks = []Block{}
		}
	}
	return sections
}

func parseParagraph(p string) []Block {
	var out []Block
	var d directives
	var buf strings.Builder

	emit := func() {
		text := strings.TrimSpace(spaceRe.ReplaceAllString(buf.String(), " "))
		buf.Reset()
		if text == "" {
			return
		}
		out = append(out, Block{Kind: KindSpeech, Text: text, Provider: d.provider, Voice: d.voice, Speed: d.speed, Style: d.style})
	}

	last := 0
	for _, m := range tagRe.FindAllStringSubmatchIndex(p, -1) {
		name := strings.ToLower(p[m[2]:m[3]])
		arg := strings.TrimSpace(p[m[4]:m[5]])
		switch name {
		case "pause", "wait", "silence":
			buf.WriteString(p[last:m[0]])
			emit()
			out = append(out, Block{Kind: KindPause, PauseMs: ParseDuration(arg)})
		case "audio", "clip", "sound":
			buf.WriteString(p[last:m[0]])
			emit()
			if name := ClipName(arg); name != "" {
				out = append(out, Block{Kind: KindClip, Text: name})
			}
		case "break":
			buf.WriteString(p[last:m[0]])
			emit()
		case "voice", "provider", "speed", "style":
			buf.WriteString(p[last:m[0]])
			emit()
			switch name {
			case "voice":
				d.voice = arg
			case "provider":
				d.provider = arg
			case "style":
				d.style = arg
			case "speed":
				if f, err := strconv.ParseFloat(arg, 64); err == nil && f > 0 {
					f = clamp(f, 0.25, 4)
					d.speed = &f
				} else {
					d.speed = nil
				}
			}
		default:
			buf.WriteString(p[last:m[1]]) // unknown tag: keep verbatim
		}
		last = m[1]
	}
	buf.WriteString(p[last:])
	emit()
	return out
}

// ParseDuration accepts "1.5s", "500ms", "2" (seconds) or "" (default).
func ParseDuration(s string) int {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return DefaultPauseMs
	}
	m := durationRe.FindStringSubmatch(s)
	if m == nil {
		return DefaultPauseMs
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	ms := v * 1000
	if strings.HasPrefix(m[2], "m") {
		ms = v
	}
	return int(clamp(ms, 0, MaxPauseMs))
}

func FormatDuration(ms int) string {
	if ms%1000 == 0 {
		return fmt.Sprintf("%ds", ms/1000)
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return strconv.FormatFloat(float64(ms)/1000, 'f', -1, 64) + "s"
}

// Serialize renders sections back to markup. Parse(Serialize(x)) == x.
func Serialize(sections []Section) string {
	var b strings.Builder
	for i, s := range sections {
		if i > 0 || s.Title != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString("# " + s.Title)
			b.WriteString("\n\n")
		}
		for _, bl := range s.Blocks {
			if bl.Kind == KindPause {
				b.WriteString("[pause " + FormatDuration(bl.PauseMs) + "]\n\n")
				continue
			}
			if bl.Kind == KindClip {
				b.WriteString("[audio: " + bl.Text + "]\n\n")
				continue
			}
			if bl.Provider != "" {
				b.WriteString("[provider: " + bl.Provider + "] ")
			}
			if bl.Voice != "" {
				b.WriteString("[voice: " + bl.Voice + "] ")
			}
			if bl.Speed != nil {
				b.WriteString("[speed: " + strconv.FormatFloat(*bl.Speed, 'f', -1, 64) + "] ")
			}
			if bl.Style != "" {
				b.WriteString("[style: " + bl.Style + "] ")
			}
			b.WriteString(bl.Text)
			b.WriteString("\n\n")
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// ClipName tidies a file name for use in [audio: …]: no brackets, one line,
// single spaces.
func ClipName(name string) string {
	name = strings.NewReplacer("[", "(", "]", ")", "{{", "(", "}}", ")").Replace(name)
	return strings.TrimSpace(spaceRe.ReplaceAllString(name, " "))
}

var varRe = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)

// ApplyVariables replaces {{name}} with values; unknown names are left as-is.
func ApplyVariables(text string, vars map[string]string) string {
	return varRe.ReplaceAllStringFunc(text, func(m string) string {
		name := varRe.FindStringSubmatch(m)[1]
		if v, ok := vars[name]; ok {
			return v
		}
		return m
	})
}

// VariableNames lists the distinct {{names}} in text, in order of first use.
func VariableNames(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range varRe.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// UnresolvedVariables lists {{names}} in text that have no value.
func UnresolvedVariables(text string, vars map[string]string) []string {
	var out []string
	for _, m := range varRe.FindAllStringSubmatch(text, -1) {
		if _, ok := vars[m[1]]; !ok {
			out = append(out, m[1])
		}
	}
	return out
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
