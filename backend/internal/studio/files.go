package studio

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// InFile is one uploaded file (zips are expanded into these).
type InFile struct {
	Name string
	Data []byte
}

type Kind int

const (
	KindOther Kind = iota
	KindAudio
	KindCaptions
	KindText
	KindDocx
)

func Classify(name string) Kind {
	switch strings.ToLower(path.Ext(name)) {
	case ".wav", ".mp3", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".flac", ".webm", ".aif", ".aiff":
		return KindAudio
	case ".srt", ".vtt":
		return KindCaptions
	case ".txt":
		return KindText
	case ".docx":
		return KindDocx
	}
	return KindOther
}

// Mime guesses an audio file's content type for serving it back.
func Mime(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a", ".aac":
		return "audio/mp4"
	case ".ogg", ".oga", ".opus":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".webm":
		return "audio/webm"
	}
	return "application/octet-stream"
}

// Expand replaces zip files with their contents, skipping folders and OS junk.
func Expand(files []InFile, maxTotal int64) ([]InFile, error) {
	var out []InFile
	var total int64
	for _, f := range files {
		if strings.ToLower(path.Ext(f.Name)) != ".zip" {
			out = append(out, f)
			total += int64(len(f.Data))
			continue
		}
		zr, err := zip.NewReader(bytes.NewReader(f.Data), int64(len(f.Data)))
		if err != nil {
			return nil, fmt.Errorf("%s is not a readable zip: %v", f.Name, err)
		}
		for _, zf := range zr.File {
			base := path.Base(zf.Name)
			if zf.FileInfo().IsDir() || strings.HasPrefix(zf.Name, "__MACOSX/") || strings.HasPrefix(base, ".") || Classify(base) == KindOther {
				continue
			}
			total += int64(zf.UncompressedSize64)
			if total > maxTotal {
				return nil, fmt.Errorf("the files are too large once unzipped (over %d MB)", maxTotal>>20)
			}
			rc, err := zf.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(io.LimitReader(rc, maxTotal))
			rc.Close()
			if err != nil {
				return nil, err
			}
			out = append(out, InFile{Name: zf.Name, Data: data})
		}
	}
	SortNatural(out)
	return out, nil
}

var digits = regexp.MustCompile(`\d+|\D+`)

// naturalLess orders "block 2" before "block 10".
func naturalLess(a, b string) bool {
	pa, pb := digits.FindAllString(strings.ToLower(a), -1), digits.FindAllString(strings.ToLower(b), -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil && na != nb {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

func SortNatural(f []InFile) {
	sort.SliceStable(f, func(i, j int) bool { return naturalLess(f[i].Name, f[j].Name) })
}

// Cue is one subtitle line with its timing.
type Cue struct {
	StartMs, EndMs int
	Text           string
}

var (
	timeRe = regexp.MustCompile(`(?:(\d+):)?(\d{1,2}):(\d{2})[.,](\d{1,3})`)
	tagRe  = regexp.MustCompile(`<[^>]+>|\{\\[^}]*\}`)
)

func parseTime(s string) (int, bool) {
	m := timeRe.FindStringSubmatch(s)
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	se, _ := strconv.Atoi(m[3])
	frac := (m[4] + "00")[:3]
	ms, _ := strconv.Atoi(frac)
	return ((h*60+mi)*60+se)*1000 + ms, true
}

// ParseCaptions reads SRT or WebVTT.
func ParseCaptions(data []byte) []Cue {
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\uFEFF"), "\r\n", "\n")
	var cues []Cue
	for _, chunk := range regexp.MustCompile(`\n\s*\n`).Split(text, -1) {
		lines := strings.Split(strings.TrimSpace(chunk), "\n")
		for i, l := range lines {
			if !strings.Contains(l, "-->") {
				continue
			}
			parts := strings.SplitN(l, "-->", 2)
			st, ok1 := parseTime(parts[0])
			en, ok2 := parseTime(parts[1])
			if !ok1 || !ok2 {
				break
			}
			body := strings.TrimSpace(tagRe.ReplaceAllString(strings.Join(lines[i+1:], " "), ""))
			body = strings.Join(strings.Fields(body), " ")
			if body != "" {
				cues = append(cues, Cue{StartMs: st, EndMs: en, Text: body})
			}
			break
		}
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].StartMs < cues[j].StartMs })
	return cues
}

// DocxText pulls paragraphs out of a .docx (Murf's script export).
func DocxText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("not a readable .docx: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		defer rc.Close()
		dec := xml.NewDecoder(rc)
		var paras []string
		var cur strings.Builder
		inText := false
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			switch t := tok.(type) {
			case xml.StartElement:
				switch t.Name.Local {
				case "t":
					inText = true
				case "tab":
					cur.WriteString(" ")
				}
			case xml.EndElement:
				switch t.Name.Local {
				case "t":
					inText = false
				case "p":
					paras = append(paras, cur.String())
					cur.Reset()
				}
			case xml.CharData:
				if inText {
					cur.Write(t)
				}
			}
		}
		return strings.Join(paras, "\n"), nil
	}
	return "", fmt.Errorf("no document text in the .docx")
}

// TextToScript turns exported script text into portal markup: every non-empty
// line becomes its own block, unless the text already uses blank lines to
// separate blocks. Headings ("# Menu") are kept.
func TextToScript(text string) string {
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n")
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	if strings.Contains(text, "\n\n") {
		return text
	}
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n\n")
}

// CleanName makes a readable label from a file name: "02_welcome-msg.mp3" -> "Welcome msg".
func CleanName(name string) string {
	base := strings.TrimSuffix(path.Base(name), path.Ext(name))
	base = strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r == '.' {
			return ' '
		}
		return r
	}, base)
	base = strings.TrimLeftFunc(base, func(r rune) bool { return unicode.IsDigit(r) || unicode.IsSpace(r) })
	base = strings.Join(strings.Fields(base), " ")
	if base == "" {
		return "Imported audio"
	}
	r := []rune(base)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}
