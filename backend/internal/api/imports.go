package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"strings"
	"time"

	"recording-manager/internal/audio"
	"recording-manager/internal/llm"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
	"recording-manager/internal/store"
	"recording-manager/internal/studio"
	"recording-manager/internal/suggest"
)

// importTarget is where imported greetings land.
type importTarget struct {
	CustomerID string `json:"customer_id"`
	ProjectID  string `json:"project_id"`
	NewProject string `json:"new_project_name"` // create this project for the import
}

func (a *API) resolveTarget(ctx context.Context, t importTarget, userID string) (customer, project *string, err error) {
	cid := t.CustomerID
	customer = &cid
	if t.ProjectID == "" && strings.TrimSpace(t.NewProject) != "" {
		name := t.NewProject
		id, err := a.store.SaveProject(ctx, "", store.ProjectInput{CustomerID: &cid, Name: &name}, userID)
		if err != nil {
			return nil, nil, err
		}
		t.ProjectID = id
	}
	pid := t.ProjectID
	return customer, &pid, nil
}

type importResult struct {
	ProjectID string        `json:"project_id"`
	Greetings []importedOne `json:"greetings"`
	Notes     []string      `json:"notes"`
}

type importedOne struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ---- ElevenLabs Studio ----------------------------------------------------------------

func (a *API) elClient(r *http.Request) (studio.ElevenLabs, models.Provider, error) {
	p, err := a.store.GetProvider(r.Context(), r.PathValue("provider"))
	if err != nil {
		return studio.ElevenLabs{}, p, err
	}
	if p.Type != "elevenlabs" {
		return studio.ElevenLabs{}, p, fmt.Errorf("%w: %s is not an ElevenLabs provider", store.ErrInvalid, p.Label)
	}
	if p.APIKey == "" {
		return studio.ElevenLabs{}, p, fmt.Errorf("%w: add an API key to %s first", store.ErrInvalid, p.Label)
	}
	return studio.ElevenLabs{BaseURL: p.BaseURL, APIKey: p.APIKey}, p, nil
}

func (a *API) elProjects(w http.ResponseWriter, r *http.Request) error {
	c, _, err := a.elClient(r)
	if err != nil {
		return err
	}
	ps, err := c.Projects(r.Context())
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	return writeJSON(w, ps)
}

func (a *API) elProject(w http.ResponseWriter, r *http.Request) error {
	c, _, err := a.elClient(r)
	if err != nil {
		return err
	}
	p, err := c.Project(r.Context(), r.PathValue("project"))
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	return writeJSON(w, p)
}

// elImport brings ElevenLabs Studio chapters in as greetings: one greeting per
// chapter, one block per Studio paragraph, voices kept. The chapter's latest
// render is stored with the greeting.
func (a *API) elImport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		importTarget
		Project  string   `json:"project"`
		Chapters []string `json:"chapters"`
		Audio    bool     `json:"audio"`
		Tags     []string `json:"tags"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if len(in.Chapters) == 0 {
		return fmt.Errorf("%w: choose at least one chapter", store.ErrInvalid)
	}
	c, prov, err := a.elClient(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	proj, err := c.Project(ctx, in.Project)
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	if in.NewProject == "-" {
		in.NewProject = proj.Name // "-" = name it after the Studio project
	}
	customer, project, err := a.resolveTarget(ctx, in.importTarget, uid(r))
	if err != nil {
		return err
	}
	res := importResult{ProjectID: *project, Greetings: []importedOne{}, Notes: []string{}}
	for _, ch := range proj.Chapters {
		if !contains(in.Chapters, ch.ID) {
			continue
		}
		paras, err := c.ChapterParagraphs(ctx, proj.ID, ch.ID, proj.Voices)
		if err != nil {
			return fmt.Errorf("%w: %s: %v", store.ErrInvalid, ch.Name, err)
		}
		if len(paras) == 0 {
			res.Notes = append(res.Notes, fmt.Sprintf("%s has no text; skipped.", ch.Name))
			continue
		}
		main := mostCommonVoice(paras)
		var sb strings.Builder
		for i, p := range paras {
			if i > 0 {
				sb.WriteString("\n\n")
			}
			if p.Voice != main && p.Voice != "" {
				sb.WriteString("[voice: " + p.Voice + "] ")
			}
			sb.WriteString(p.Text)
		}
		name := ch.Name
		if len(proj.Chapters) == 1 {
			name = proj.Name
		}
		spec := store.ImportSpec{Name: name, Source: "ElevenLabs Studio", CustomerID: customer, ProjectID: project,
			Provider: prov.ID, Voice: main, Tags: in.Tags, Script: sb.String()}
		if in.Audio {
			data, ok, err := c.ChapterAudio(ctx, proj.ID, ch.ID)
			switch {
			case err != nil:
				res.Notes = append(res.Notes, fmt.Sprintf("%s: couldn't download its audio (%v); the script was imported.", name, err))
			case !ok:
				res.Notes = append(res.Notes, fmt.Sprintf("%s hasn't been converted in ElevenLabs yet, so there was no audio to bring over.", name))
			default:
				pcm, err := a.ffmpeg.Decode(ctx, data, 0)
				if err != nil {
					res.Notes = append(res.Notes, fmt.Sprintf("%s: the downloaded audio couldn't be read.", name))
					break
				}
				if len(paras) == 1 {
					spec.Clips = []store.Clip{{Label: "ElevenLabs Studio", PCM: pcm}}
				} else {
					spec.Files = []models.File{{Name: name + ".mp3", Mime: "audio/mpeg", Data: data, DurationMs: audio.DurationMs(pcm)}}
				}
			}
		}
		id, notes, err := a.store.ImportGreeting(ctx, spec, uid(r))
		if err != nil {
			return err
		}
		res.Notes = append(res.Notes, notes...)
		res.Greetings = append(res.Greetings, importedOne{ID: id, Name: name})
	}
	return writeJSON(w, res)
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func mostCommonVoice(ps []studio.Paragraph) string {
	n := map[string]int{}
	best := ""
	for _, p := range ps {
		n[p.Voice] += len(p.Text)
		if n[p.Voice] > n[best] {
			best = p.Voice
		}
	}
	return best
}

// ---- Files (Murf exports and others) --------------------------------------------------

const maxImport = 200 << 20

var sourceLabels = map[string]string{"murf": "Murf", "elevenlabs": "ElevenLabs", "": "Files", "other": "Files"}

// fileImport builds greetings from exported files (see buildFileSpec). With a
// "plan" from analyzeImport, it splits them into several greetings.
func (a *API) fileImport(w http.ResponseWriter, r *http.Request) error {
	files, form, err := readImportForm(w, r)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err != nil {
		return err
	}
	ctx := r.Context()
	decode := func(f studio.InFile) ([]byte, error) {
		pcm, err := a.ffmpeg.Decode(ctx, f.Data, 0)
		if err != nil {
			return nil, fmt.Errorf("%w: couldn't read %s as audio", store.ErrInvalid, path.Base(f.Name))
		}
		return pcm, nil
	}
	spec, notes, err := buildFileSpec(files, form, decode)
	if err != nil {
		return err
	}
	customer, project, err := a.resolveTarget(ctx, importTarget{CustomerID: form("customer_id"), ProjectID: form("project_id"), NewProject: form("new_project_name")}, uid(r))
	if err != nil {
		return err
	}
	spec.CustomerID, spec.ProjectID = customer, project

	specs := []store.ImportSpec{spec}
	if raw := form("plan"); raw != "" {
		var plan suggest.Plan
		if err := json.Unmarshal([]byte(raw), &plan); err != nil {
			return fmt.Errorf("%w: bad split plan: %v", store.ErrInvalid, err)
		}
		if specs, notes, err = splitSpec(spec, plan, notes); err != nil {
			return err
		}
	}
	res := importResult{ProjectID: *project, Greetings: []importedOne{}, Notes: notes}
	for _, sp := range specs {
		id, more, err := a.store.ImportGreeting(ctx, sp, uid(r))
		if err != nil {
			return err
		}
		res.Greetings = append(res.Greetings, importedOne{ID: id, Name: sp.Name})
		for _, m := range more {
			if len(specs) > 1 {
				m = sp.Name + ": " + m
			}
			res.Notes = append(res.Notes, m)
		}
	}
	return writeJSON(w, res)
}

// readImportForm parses a file-import upload and expands any zips in it.
func readImportForm(w http.ResponseWriter, r *http.Request) ([]studio.InFile, func(string) string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImport+(1<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, nil, fmt.Errorf("%w: the upload is too large or incomplete (%v)", store.ErrInvalid, err)
	}
	form := func(k string) string { return strings.TrimSpace(r.FormValue(k)) }
	var raw []studio.InFile
	for _, fh := range r.MultipartForm.File["files"] {
		f, err := fh.Open()
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, maxImport))
		f.Close()
		if err != nil {
			return nil, nil, err
		}
		raw = append(raw, studio.InFile{Name: fh.Filename, Data: data})
	}
	files, err := studio.Expand(raw, maxImport)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	return files, form, nil
}

// buildFileSpec turns uploaded files into one greeting:
//   - one audio file + subtitles (SRT/VTT): each subtitle becomes a block and the
//     audio is cut at the subtitle timings. Murf exports both.
//   - a script (pasted, .txt or .docx) + one audio file per block: matched in order.
//   - audio files only: one block per file, named after the file.
//
// Audio that can't be matched to blocks is kept with the greeting as files. decode
// turns audio into PCM; a dry run can pass one that returns nothing.
func buildFileSpec(files []studio.InFile, form func(string) string, decode func(studio.InFile) ([]byte, error)) (spec store.ImportSpec, notes []string, err error) {
	source := sourceLabels[form("source")]
	if source == "" {
		source = "Files"
	}

	var audios, captions []studio.InFile
	scriptText := form("script")
	for _, f := range files {
		switch studio.Classify(f.Name) {
		case studio.KindAudio:
			audios = append(audios, f)
		case studio.KindCaptions:
			captions = append(captions, f)
		case studio.KindText:
			if scriptText == "" {
				scriptText = string(f.Data)
			}
		case studio.KindDocx:
			if scriptText == "" {
				t, err := studio.DocxText(f.Data)
				if err != nil {
					return spec, nil, fmt.Errorf("%w: %s: %v", store.ErrInvalid, f.Name, err)
				}
				scriptText = t
			}
		}
	}
	if len(audios) == 0 && len(captions) == 0 && scriptText == "" {
		return spec, nil, fmt.Errorf("%w: add audio, subtitles (SRT/VTT) or a script to import", store.ErrInvalid)
	}

	keep := func(f studio.InFile, pcm []byte) models.File {
		return models.File{Name: path.Base(f.Name), Mime: studio.Mime(f.Name), Data: f.Data, DurationMs: audio.DurationMs(pcm)}
	}
	label := func(f studio.InFile) string { return source + ": " + path.Base(f.Name) }

	spec = store.ImportSpec{Source: source, Provider: form("provider"), Voice: form("voice"), Name: form("name")}
	if t := form("tags"); t != "" {
		spec.Tags = strings.Split(t, ",")
	}
	notes = []string{}

	switch {
	case len(captions) == 1 && len(audios) == 1:
		cues := studio.ParseCaptions(captions[0].Data)
		if len(cues) == 0 {
			return spec, nil, fmt.Errorf("%w: %s has no subtitle lines", store.ErrInvalid, path.Base(captions[0].Name))
		}
		pcm, err := decode(audios[0])
		if err != nil {
			return spec, nil, err
		}
		texts := make([]string, len(cues))
		for i, c := range cues {
			texts[i] = c.Text
			end := c.EndMs + 150 // keep the tail of the last word
			if i+1 < len(cues) && end > cues[i+1].StartMs {
				end = cues[i+1].StartMs
			}
			spec.Clips = append(spec.Clips, store.Clip{Label: fmt.Sprintf("%s: line %d", source, i+1), PCM: cut(pcm, c.StartMs-50, end)})
		}
		spec.Script = strings.Join(texts, "\n\n")
		spec.Files = []models.File{keep(audios[0], pcm)}
		if spec.Name == "" {
			spec.Name = studio.CleanName(audios[0].Name)
		}
	case len(captions) > 1 && len(captions) == len(audios):
		// Split-by-block export: one subtitle file and one audio file per block.
		var texts []string
		for i := range captions {
			var parts []string
			for _, c := range studio.ParseCaptions(captions[i].Data) {
				parts = append(parts, c.Text)
			}
			texts = append(texts, strings.Join(parts, " "))
			pcm, err := decode(audios[i])
			if err != nil {
				return spec, nil, err
			}
			spec.Clips = append(spec.Clips, store.Clip{Label: label(audios[i]), PCM: pcm})
		}
		spec.Script = strings.Join(texts, "\n\n")
	default:
		if len(captions) > 0 && scriptText == "" {
			var parts []string
			for _, cf := range captions {
				for _, c := range studio.ParseCaptions(cf.Data) {
					parts = append(parts, c.Text)
				}
			}
			scriptText = strings.Join(parts, "\n")
		}
		spec.Script = studio.TextToScript(scriptText)
		blocks := countSpeech(spec.Script)
		switch {
		case spec.Script == "" && len(audios) > 0:
			// Audio only: a block per file, so each can be replaced or re-recorded later.
			var names []string
			for _, f := range audios {
				pcm, err := decode(f)
				if err != nil {
					return spec, nil, err
				}
				names = append(names, studio.CleanName(f.Name))
				spec.Clips = append(spec.Clips, store.Clip{Label: label(f), PCM: pcm})
			}
			spec.Script = strings.Join(names, "\n\n")
			notes = append(notes, "There was no script, so each block is named after its file. Replace the names with the words spoken before regenerating anything.")
		case len(audios) == 1 && blocks > 1:
			pcm, err := decode(audios[0])
			if err != nil {
				return spec, nil, err
			}
			spec.Files = []models.File{keep(audios[0], pcm)}
			notes = append(notes, fmt.Sprintf("One audio file can't be split into %d blocks without timings, so it's kept as a file. Export subtitles (SRT) with the audio to split it automatically.", blocks))
		default:
			for _, f := range audios {
				pcm, err := decode(f)
				if err != nil {
					return spec, nil, err
				}
				spec.Clips = append(spec.Clips, store.Clip{Label: label(f), PCM: pcm})
			}
			if len(audios) > 0 && len(audios) < blocks {
				notes = append(notes, fmt.Sprintf("%d audio files for %d blocks: the first %d blocks got a recording, in file-name order.", len(audios), blocks, len(audios)))
			}
		}
		if spec.Name == "" && len(audios) > 0 {
			spec.Name = studio.CleanName(audios[0].Name)
		}
	}
	if spec.Name == "" {
		spec.Name = "Imported from " + source
	}
	if len(captions) > 1 && len(captions) != len(audios) {
		notes = append(notes, fmt.Sprintf("%d subtitle files and %d audio files don't pair up, so the audio wasn't cut by timing.", len(captions), len(audios)))
	}

	return spec, notes, nil
}

// analyzeImport reads an upload like fileImport, without decoding audio or saving
// anything, and asks an AI writer how to split it into greetings. It streams
// progress like suggestStream and ends with {"type":"done","lines":[...],"plan":{...}}.
func (a *API) analyzeImport(w http.ResponseWriter, r *http.Request) error {
	files, form, err := readImportForm(w, r)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err != nil {
		return err
	}
	spec, _, err := buildFileSpec(files, form, func(studio.InFile) ([]byte, error) { return []byte{}, nil })
	if err != nil {
		return err
	}
	lines := suggest.Lines(spec.Script)
	if len(lines) == 0 {
		return fmt.Errorf("%w: there is no script to split: add subtitles or a script", store.ErrInvalid)
	}
	ad, err := a.store.LLMAdapter(r.Context(), form("llm"))
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	hints := suggest.SplitHints{Instructions: form("split_instructions")}
	if id := form("customer_id"); id != "" {
		if c, err := a.store.GetCustomer(r.Context(), id); err == nil {
			hints.CompanyName, hints.Profile = c.Name, c.Profile.V
		}
	}

	st := startStream(w)
	defer st.close()
	ctx, cancel := context.WithTimeout(r.Context(), suggestTimeout)
	defer cancel()
	start := time.Now()
	log.Printf("import split: llm=%s lines=%d started", form("llm"), len(lines))
	plan, err := suggest.Split(ctx, ad, lines, hints, func(e llm.Event) { st.send(e) })
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("the AI writer took longer than %s and was stopped", suggestTimeout)
	}
	if err != nil {
		log.Printf("import split: failed after %s: %v", time.Since(start).Round(time.Second), err)
		st.send(map[string]any{"type": "error", "error": err.Error()})
		return nil
	}
	log.Printf("import split: done in %s, %d greetings", time.Since(start).Round(time.Second), len(plan.Greetings))
	st.send(map[string]any{"type": "done", "lines": lines, "plan": plan})
	return nil
}

// splitSpec turns one imported greeting into several, following a split plan.
// Recordings cut per line are joined to match the plan's blocks.
func splitSpec(spec store.ImportSpec, plan suggest.Plan, notes []string) ([]store.ImportSpec, []string, error) {
	lines := suggest.Lines(spec.Script)
	if plan.LineCount != len(lines) {
		return nil, nil, fmt.Errorf("%w: the files have changed since they were analysed (%d lines, the plan has %d); analyse them again", store.ErrInvalid, len(lines), plan.LineCount)
	}
	plan.Normalize(lines, false)
	parts := plan.Apply(lines)
	if len(parts) == 0 {
		return nil, nil, fmt.Errorf("%w: no greetings are selected to import", store.ErrInvalid)
	}
	var out []store.ImportSpec
	for i, p := range parts {
		sp := spec
		sp.Name, sp.Script, sp.Variables, sp.Clips, sp.Files = p.Name, p.Script, p.Variables, nil, nil
		sp.Tags = append([]string{}, spec.Tags...)
		if p.Type != "" && p.Type != "other" {
			sp.Tags = append(sp.Tags, strings.ReplaceAll(p.Type, "_", "-"))
		}
		// Clips must fill blocks from the first one on, so stop at the first block without a recording.
		for _, src := range p.Sources {
			var pcm []byte
			ok := true
			for _, li := range src {
				if li >= len(spec.Clips) {
					ok = false
					break
				}
				pcm = append(pcm, spec.Clips[li].PCM...)
			}
			if !ok {
				break
			}
			sp.Clips = append(sp.Clips, store.Clip{Label: spec.Clips[src[0]].Label, PCM: pcm})
		}
		if i == 0 && len(spec.Files) > 0 {
			sp.Files = spec.Files
			if len(parts) > 1 {
				notes = append(notes, fmt.Sprintf("The original audio file is kept with %q.", p.Name))
			}
		}
		out = append(out, sp)
	}
	return out, notes, nil
}

// cut returns the PCM between two times, clamped to the audio.
func cut(pcm []byte, fromMs, toMs int) []byte {
	const bytesPerMs = audio.SampleRate * 2 / 1000
	a, b := max(fromMs, 0)*bytesPerMs, toMs*bytesPerMs
	if b > len(pcm) {
		b = len(pcm) &^ 1
	}
	if a >= b {
		return []byte{}
	}
	return pcm[a:b]
}

func countSpeech(src string) int {
	n := 0
	for _, sec := range scriptParse(src) {
		for _, b := range sec.Blocks {
			if b.Kind == "speech" {
				n++
			}
		}
	}
	return n
}

var scriptParse = script.Parse
