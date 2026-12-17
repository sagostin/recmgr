// Package studio reads projects from other voice studios so they can be
// imported: ElevenLabs Studio over its API, and exported files (Murf and others).
package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// ElevenLabs talks to the ElevenLabs Studio API with an existing provider's key.
type ElevenLabs struct {
	BaseURL string
	APIKey  string
}

var client = &http.Client{Timeout: 5 * time.Minute}

func (e ElevenLabs) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	base := strings.TrimRight(e.BaseURL, "/")
	if base == "" {
		base = "https://api.elevenlabs.io"
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("xi-api-key", e.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ElevenLabs: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		var e struct {
			Detail struct {
				Message string `json:"message"`
			} `json:"detail"`
		}
		if json.Unmarshal(data, &e) == nil && e.Detail.Message != "" {
			msg = e.Detail.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("ElevenLabs %s: %s", resp.Status, msg)
	}
	return data, nil
}

type ELProject struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	CreatedAt    int64  `json:"created_at"`
	State        string `json:"state"`
	Downloadable bool   `json:"can_be_downloaded"`
}

func (e ElevenLabs) Projects(ctx context.Context) ([]ELProject, error) {
	data, err := e.do(ctx, "GET", "/v1/studio/projects", nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Projects []struct {
			ProjectID       string `json:"project_id"`
			Name            string `json:"name"`
			CreateDateUnix  int64  `json:"create_date_unix"`
			State           string `json:"state"`
			CanBeDownloaded bool   `json:"can_be_downloaded"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	out := []ELProject{}
	for _, p := range resp.Projects {
		out = append(out, ELProject{ID: p.ProjectID, Name: p.Name, CreatedAt: p.CreateDateUnix, State: p.State, Downloadable: p.CanBeDownloaded})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

type ELChapter struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Downloadable bool   `json:"can_be_downloaded"`
	Converted    bool   `json:"converted"`
}

type ELProjectDetail struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Chapters []ELChapter       `json:"chapters"`
	Voices   map[string]string `json:"-"` // project_voice_ref_id -> voice_id
}

func (e ElevenLabs) Project(ctx context.Context, id string) (ELProjectDetail, error) {
	data, err := e.do(ctx, "GET", "/v1/studio/projects/"+url.PathEscape(id), nil)
	if err != nil {
		return ELProjectDetail{}, err
	}
	var resp struct {
		ProjectID string `json:"project_id"`
		Name      string `json:"name"`
		Chapters  []struct {
			ChapterID              string `json:"chapter_id"`
			Name                   string `json:"name"`
			CanBeDownloaded        bool   `json:"can_be_downloaded"`
			LastConversionDateUnix *int64 `json:"last_conversion_date_unix"`
		} `json:"chapters"`
		Voices []struct {
			Ref     string `json:"project_voice_ref_id"`
			VoiceID string `json:"voice_id"`
		} `json:"voices"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return ELProjectDetail{}, err
	}
	out := ELProjectDetail{ID: resp.ProjectID, Name: resp.Name, Chapters: []ELChapter{}, Voices: map[string]string{}}
	for _, c := range resp.Chapters {
		out.Chapters = append(out.Chapters, ELChapter{ID: c.ChapterID, Name: c.Name, Downloadable: c.CanBeDownloaded, Converted: c.LastConversionDateUnix != nil})
	}
	for _, v := range resp.Voices {
		out.Voices[v.Ref] = v.VoiceID
	}
	return out, nil
}

// Paragraph is one Studio block: its text and the voice that reads it.
type Paragraph struct {
	Text  string
	Voice string
}

// ChapterParagraphs reads a chapter's blocks. A block whose nodes use several
// voices is split, one paragraph per voice run.
func (e ElevenLabs) ChapterParagraphs(ctx context.Context, projectID, chapterID string, voices map[string]string) ([]Paragraph, error) {
	data, err := e.do(ctx, "GET", "/v1/studio/projects/"+url.PathEscape(projectID)+"/chapters/"+url.PathEscape(chapterID), nil)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Content struct {
			Blocks []struct {
				Nodes []struct {
					Type    string `json:"type"`
					Text    string `json:"text"`
					Ref     string `json:"project_voice_ref_id"`
					VoiceID string `json:"voice_id"`
				} `json:"nodes"`
			} `json:"blocks"`
		} `json:"content"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	var out []Paragraph
	for _, b := range resp.Content.Blocks {
		var cur *Paragraph
		for _, n := range b.Nodes {
			if n.Type != "tts_node" {
				continue
			}
			v := voices[n.Ref]
			if v == "" {
				v = n.VoiceID
			}
			if cur != nil && cur.Voice == v {
				cur.Text += n.Text
				continue
			}
			out = append(out, Paragraph{Text: n.Text, Voice: v})
			cur = &out[len(out)-1]
		}
	}
	clean := out[:0]
	for _, p := range out {
		p.Text = strings.Join(strings.Fields(p.Text), " ")
		if p.Text != "" {
			clean = append(clean, p)
		}
	}
	return clean, nil
}

// ChapterAudio downloads the newest converted render of a chapter as MP3.
// ok is false when the chapter has never been converted.
func (e ElevenLabs) ChapterAudio(ctx context.Context, projectID, chapterID string) (data []byte, ok bool, err error) {
	base := "/v1/studio/projects/" + url.PathEscape(projectID) + "/chapters/" + url.PathEscape(chapterID) + "/snapshots"
	raw, err := e.do(ctx, "GET", base, nil)
	if err != nil {
		return nil, false, err
	}
	var resp struct {
		Snapshots []struct {
			ID        string `json:"chapter_snapshot_id"`
			CreatedAt int64  `json:"created_at_unix"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, false, err
	}
	if len(resp.Snapshots) == 0 {
		return nil, false, nil
	}
	sort.Slice(resp.Snapshots, func(i, j int) bool { return resp.Snapshots[i].CreatedAt > resp.Snapshots[j].CreatedAt })
	data, err = e.do(ctx, "POST", base+"/"+url.PathEscape(resp.Snapshots[0].ID)+"/stream", map[string]any{"convert_to_mpeg": true})
	return data, err == nil, err
}
