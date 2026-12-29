// Package api exposes the REST API under /api.
package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"recording-manager/internal/audio"
	"recording-manager/internal/llm"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
	"recording-manager/internal/store"
	"recording-manager/internal/suggest"
	"recording-manager/internal/tts"
	"recording-manager/internal/worker"
)

type API struct {
	store   *store.Store
	worker  *worker.Worker
	ffmpeg  audio.FFmpeg
	logins  *limiter
	shares  *limiter // public share links: email checks and posts
	setupMu sync.Mutex
}

func New(s *store.Store, w *worker.Worker, f audio.FFmpeg) *API {
	return &API{store: s, worker: w, ffmpeg: f, logins: &limiter{hits: map[string][]time.Time{}}, shares: &limiter{hits: map[string][]time.Time{}}}
}

const (
	public = ""
	viewer = models.RoleViewer
	editor = models.RoleEditor
	admin  = models.RoleAdmin
)

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	// h registers a route with the minimum role it needs.
	h := func(pattern, role string, fn func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, a.guard(role, func(w http.ResponseWriter, r *http.Request) {
			if err := fn(w, r); err != nil {
				writeError(w, err)
			}
		}))
	}

	h("GET /api/health", public, func(w http.ResponseWriter, r *http.Request) error {
		return writeJSON(w, map[string]string{"status": "ok"})
	})
	h("GET /api/auth/status", public, a.authStatus)
	h("POST /api/auth/setup", public, a.setup)
	h("POST /api/auth/login", public, a.login)
	h("POST /api/auth/logout", public, a.logout)
	h("PUT /api/me", viewer, a.updateMe)

	h("GET /api/users", admin, a.listUsers)
	h("POST /api/users", admin, a.createUser)
	h("PUT /api/users/{id}", admin, a.updateUser)
	h("DELETE /api/users/{id}", admin, a.deleteUser)

	h("GET /api/meta", viewer, a.meta)

	h("GET /api/providers", viewer, a.listProviders)
	h("POST /api/providers", admin, a.createProvider)
	h("PUT /api/providers/{id}", admin, a.updateProvider)
	h("DELETE /api/providers/{id}", admin, a.deleteProvider)
	h("GET /api/providers/{id}/voices", viewer, a.voices)
	h("POST /api/providers/{id}/test", editor, a.testProvider)
	h("GET /api/providers/{id}/samples", viewer, a.cachedSamples)
	h("GET /api/providers/{id}/sample", editor, a.voiceSample)

	h("GET /api/customers", viewer, a.listCustomers)
	h("POST /api/customers", editor, a.saveCustomer)
	h("GET /api/customers/{id}", viewer, a.getCustomer)
	h("PUT /api/customers/{id}", editor, a.saveCustomer)
	h("DELETE /api/customers/{id}", editor, a.deleteCustomer)

	h("GET /api/writing-rules", viewer, a.listWritingRules)
	h("POST /api/writing-rules", editor, a.saveWritingRule)
	h("PUT /api/writing-rules/{id}", editor, a.saveWritingRule)
	h("DELETE /api/writing-rules/{id}", editor, a.deleteWritingRule)
	h("GET /api/pronunciations", viewer, a.listPronunciations)
	h("POST /api/pronunciations", editor, a.savePronunciation)
	h("PUT /api/pronunciations/{id}", editor, a.savePronunciation)
	h("DELETE /api/pronunciations/{id}", editor, a.deletePronunciation)

	h("POST /api/suggest", editor, a.suggest)
	h("POST /api/suggest/stream", editor, a.suggestStream)
	h("POST /api/parse", viewer, a.parse)

	h("GET /api/greetings", viewer, a.listGreetings)
	h("GET /api/tags", viewer, a.listTags)
	h("POST /api/greetings", editor, a.createGreeting)
	h("POST /api/greetings/batch", editor, a.createGreetings)
	h("POST /api/greetings/copy", editor, a.copyGreetings)

	h("GET /api/projects", viewer, a.listProjects)
	h("POST /api/projects", editor, a.saveProject)
	h("GET /api/projects/{id}", viewer, a.getProject)
	h("PUT /api/projects/{id}", editor, a.saveProject)
	h("DELETE /api/projects/{id}", editor, a.deleteProject)
	h("POST /api/projects/{id}/clone", editor, a.cloneProject)

	h("GET /api/greetings/{id}/files", viewer, a.listFiles)
	h("POST /api/greetings/{id}/files", editor, a.uploadFile)
	h("GET /api/files/{id}/audio", viewer, a.fileAudio)
	h("DELETE /api/files/{id}", editor, a.deleteFile)
	h("POST /api/files/{id}/library", editor, a.saveFileToLibrary)
	h("GET /api/library", viewer, a.listAssets)
	h("POST /api/library", editor, a.uploadAssets)
	h("PATCH /api/library/{id}", editor, a.updateAsset)
	h("DELETE /api/library/{id}", editor, a.deleteAsset)
	h("GET /api/library/{id}/audio", viewer, a.assetAudio)
	h("POST /api/greetings/{id}/library/{asset}", editor, a.useAsset)

	h("GET /api/import/elevenlabs/{provider}/projects", editor, a.elProjects)
	h("GET /api/import/elevenlabs/{provider}/projects/{project}", editor, a.elProject)
	h("POST /api/import/elevenlabs/{provider}", editor, a.elImport)
	h("POST /api/import/files", editor, a.fileImport)
	h("POST /api/import/files/analyze", editor, a.analyzeImport)
	h("GET /api/greetings/{id}", viewer, a.getGreeting)
	h("PUT /api/greetings/{id}", editor, a.updateGreeting)
	h("DELETE /api/greetings/{id}", editor, a.deleteGreeting)
	h("POST /api/greetings/{id}/duplicate", editor, a.duplicateGreeting)
	h("POST /api/greetings/{id}/generate", editor, a.generate)
	h("GET /api/greetings/{id}/audio", viewer, a.greetingAudio)
	h("GET /api/greetings/{id}/timeline", viewer, a.greetingTimeline)
	h("POST /api/greetings/{id}/clips", editor, a.insertClip)
	h("POST /api/greetings/{id}/layers", editor, a.addLayer)
	h("PATCH /api/layers/{id}", editor, a.updateLayer)
	h("DELETE /api/layers/{id}", editor, a.deleteLayer)
	h("POST /api/greetings/{id}/splits", editor, a.addSplit)
	h("PATCH /api/splits/{id}", editor, a.moveSplit)
	h("DELETE /api/splits/{id}", editor, a.deleteSplit)
	h("GET /api/greetings/{id}/revisions", viewer, a.listRevisions)
	h("POST /api/greetings/{id}/revisions/{rev}/restore", editor, a.restoreRevision)
	h("PATCH /api/greetings/{id}/revisions/{rev}", editor, a.labelRevision)

	// Share links: staff manage them; anyone with a link can open it.
	h("GET /api/shares", viewer, a.listShares)
	h("POST /api/shares", editor, a.createShare)
	h("PUT /api/shares/{id}", editor, a.updateShare)
	h("DELETE /api/shares/{id}", editor, a.deleteShare)
	h("GET /api/share/{token}", public, a.shareView)
	h("POST /api/share/{token}/access", public, a.shareAccess)
	h("GET /api/share/{token}/greetings/{greeting}/audio", public, a.shareAudio)
	h("POST /api/share/{token}/requests", public, a.shareRequest)
	h("POST /api/share/{token}/requests/{request}/comments", public, a.shareComment)

	h("GET /api/requests", viewer, a.listRequests)
	h("GET /api/requests/counts", viewer, a.requestCounts)
	h("POST /api/requests", editor, a.createRequest)
	h("GET /api/requests/{id}", viewer, a.getRequest)
	h("PATCH /api/requests/{id}", editor, a.updateRequest)
	h("DELETE /api/requests/{id}", editor, a.deleteRequest)
	h("POST /api/requests/{id}/comments", editor, a.commentRequest)
	h("POST /api/requests/{id}/apply-variables", editor, a.applyRequestVariables)
	h("POST /api/requests/{id}/start", editor, a.startWork)
	h("POST /api/requests/{id}/reviews", editor, a.sendReview)
	h("POST /api/reviews/{id}/withdraw", editor, a.withdrawReview)
	h("GET /api/review/{token}", public, a.reviewView)
	h("GET /api/review/{token}/audio/{snapshot}", public, a.reviewAudio)
	h("POST /api/review/{token}/decision", public, a.reviewDecision)

	h("PATCH /api/blocks/{id}", editor, a.editBlock)
	h("POST /api/blocks/{id}/generate", editor, a.generateBlock)
	h("PUT /api/blocks/{id}/current", editor, a.setCurrent)
	h("POST /api/blocks/{id}/upload", editor, a.upload)
	h("GET /api/takes/{id}/audio", viewer, a.takeAudio)
	h("GET /api/blocks/{id}/audio", viewer, a.blockAudio)
	h("DELETE /api/takes/{id}", editor, a.deleteTake)

	return mux
}

// ---- helpers ----------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: bad JSON: %v", store.ErrInvalid, err)
	}
	return nil
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	body := map[string]any{"error": err.Error()}
	var missing *store.MissingError
	var conflict *store.ConflictError
	switch {
	case errors.As(err, &missing):
		status = http.StatusConflict
		body["missing_blocks"] = missing.Blocks
	case errors.As(err, &conflict):
		status = http.StatusConflict
		body["code"] = "script_conflict"
		body["version"] = conflict.Version
	case errors.Is(err, errUnauthenticated), errors.Is(err, errUnauthenticatedLogin):
		status = http.StatusUnauthorized
	case errors.Is(err, errEmailRequired):
		status = http.StatusForbidden
		body["code"] = "email_required"
	case errors.Is(err, errForbidden):
		status = http.StatusForbidden
	case errors.Is(err, store.ErrExpired):
		status = http.StatusGone
		body["code"] = "expired"
	case errors.Is(err, errTooMany):
		status = http.StatusTooManyRequests
	case errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, store.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, store.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, context.DeadlineExceeded):
		status = http.StatusGatewayTimeout
	default:
		log.Printf("api error: %v", err)
	}
	msg := err.Error()
	for _, prefix := range []string{store.ErrInvalid.Error() + ": ", store.ErrNotFound.Error() + ": ", store.ErrConflict.Error() + ": ", store.ErrExpired.Error() + ": ",
		errForbidden.Error() + ": ", errTooMany.Error() + ": ", errUnauthenticatedLogin.Error() + ": "} {
		msg = strings.ReplaceAll(msg, prefix, "")
	}
	body["error"] = msg
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// serveBytes sends a whole in-memory file with Content-Length and byte-range
// support. Safari will not play <audio> from a response without them.
func serveBytes(w http.ResponseWriter, r *http.Request, data []byte) {
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func filename(name, ext string) string {
	base := strings.Trim(unsafeChars.ReplaceAllString(name, "-"), "-")
	if base == "" {
		base = "greeting"
	}
	return base + "." + ext
}

// ---- meta ------------------------------------------------------------------------------

func (a *API) meta(w http.ResponseWriter, r *http.Request) error {
	return writeJSON(w, map[string]any{
		"tts_types":      tts.Types,
		"llm_types":      llm.Types,
		"formats":        audio.Formats,
		"greeting_types": suggest.Types,
	})
}

// ---- providers ---------------------------------------------------------------------------

func (a *API) listProviders(w http.ResponseWriter, r *http.Request) error {
	p, err := a.store.ListProviders(r.Context(), r.URL.Query().Get("kind"))
	if err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) createProvider(w http.ResponseWriter, r *http.Request) error {
	var in store.ProviderInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	p, err := a.store.CreateProvider(r.Context(), in)
	if err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) updateProvider(w http.ResponseWriter, r *http.Request) error {
	var in store.ProviderInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	p, err := a.store.UpdateProvider(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteProvider(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) voices(w http.ResponseWriter, r *http.Request) error {
	v, err := a.store.Voices(r.Context(), r.PathValue("id"))
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	return writeJSON(w, v)
}

// testProvider makes a real call: a short phrase for TTS (returned as WAV), a tiny prompt for LLMs.
func (a *API) testProvider(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Voice string `json:"voice"`
		Text  string `json:"text"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	p, err := a.store.GetProvider(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if p.Kind == models.KindLLM {
		ad, err := a.store.LLMAdapter(ctx, p.ID)
		if err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
		out, err := ad.GenerateJSON(ctx, llm.Request{
			System: "You are a connectivity check.",
			Prompt: `Reply with {"ok": true}.`,
			Schema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
		})
		if err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
		return writeJSON(w, map[string]string{"reply": string(out)})
	}
	ad, err := a.store.TTSAdapter(ctx, p.ID, "")
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	if in.Text == "" {
		in.Text = "Thank you for calling. This is a test of the selected voice."
	}
	if in.Voice == "" {
		views, _ := a.store.ListProviders(ctx, models.KindTTS)
		for _, v := range views {
			if v.ID == p.ID {
				in.Voice = v.DefaultVoice
			}
		}
	}
	out, err := ad.Synthesize(ctx, tts.Request{Text: in.Text, Voice: in.Voice, Speed: 1})
	if err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	pcm, err := a.ffmpeg.Decode(ctx, out.Data, out.RawRate)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	serveBytes(w, r, audio.WAV(pcm))
	return nil
}

// sampleQuery reads the text and speed a voice sample is made with.
func sampleQuery(r *http.Request) (string, float64, error) {
	text, err := store.SampleText(r.URL.Query().Get("text"))
	speed, _ := strconv.ParseFloat(r.URL.Query().Get("speed"), 64)
	return text, store.SampleSpeed(speed), err
}

// voiceSample plays a voice saying a short text: from the cache, or made once
// with the provider (which costs credits) and cached for everyone.
func (a *API) voiceSample(w http.ResponseWriter, r *http.Request) error {
	text, speed, err := sampleQuery(r)
	if err != nil {
		return err
	}
	id, voice := r.PathValue("id"), r.URL.Query().Get("voice")
	pcm, cached, err := a.store.VoiceSample(r.Context(), id, voice, text, speed, func(ctx context.Context) ([]byte, error) {
		ad, err := a.store.TTSAdapter(ctx, id, "")
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
		out, err := ad.Synthesize(ctx, tts.Request{Text: text, Voice: voice, Speed: speed})
		if err != nil {
			return nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
		}
		return a.ffmpeg.Decode(ctx, out.Data, out.RawRate)
	})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Sample-Cached", strconv.FormatBool(cached))
	serveBytes(w, r, audio.WAV(pcm))
	return nil
}

func (a *API) cachedSamples(w http.ResponseWriter, r *http.Request) error {
	text, speed, err := sampleQuery(r)
	if err != nil {
		return err
	}
	voices, err := a.store.CachedSampleVoices(r.Context(), r.PathValue("id"), text, speed)
	if err != nil {
		return err
	}
	return writeJSON(w, map[string]any{"voices": voices, "text": text})
}

// ---- customers ------------------------------------------------------------------------------

func (a *API) listCustomers(w http.ResponseWriter, r *http.Request) error {
	c, err := a.store.ListCustomers(r.Context())
	if err != nil {
		return err
	}
	if c == nil {
		c = []store.CustomerView{}
	}
	return writeJSON(w, c)
}

func (a *API) getCustomer(w http.ResponseWriter, r *http.Request) error {
	c, err := a.store.GetCustomer(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, c)
}

func (a *API) saveCustomer(w http.ResponseWriter, r *http.Request) error {
	var c models.Customer
	if err := readJSON(r, &c); err != nil {
		return err
	}
	c.ID = r.PathValue("id")
	c.UpdatedAt = time.Now()
	if err := a.store.SaveCustomer(r.Context(), &c, uid(r)); err != nil {
		return err
	}
	saved, err := a.store.GetCustomer(r.Context(), c.ID)
	if err != nil {
		return err
	}
	return writeJSON(w, saved)
}

func (a *API) deleteCustomer(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteCustomer(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- writing rules -------------------------------------------------------------------------------

func (a *API) listWritingRules(w http.ResponseWriter, r *http.Request) error {
	out, err := a.store.ListWritingRules(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, out)
}

func (a *API) saveWritingRule(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Instruction string   `json:"instruction"`
		Providers   []string `json:"providers"`
		Enabled     *bool    `json:"enabled"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	rule := models.WritingRule{ID: r.PathValue("id"), Instruction: in.Instruction, Enabled: in.Enabled == nil || *in.Enabled}
	rule.Providers.V = in.Providers
	if err := a.store.SaveWritingRule(r.Context(), &rule); err != nil {
		return err
	}
	return writeJSON(w, rule)
}

func (a *API) deleteWritingRule(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteWritingRule(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- pronunciations ----------------------------------------------------------------------------

// listPronunciations: the shared list, plus the entries of ?customer_id=, ?project_id= or
// ?greeting_id= and the levels above it (a greeting's project and customer). ?all=1 returns every entry.
func (a *API) listPronunciations(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	sc := store.PronScope{CustomerID: q.Get("customer_id"), ProjectID: q.Get("project_id"), GreetingID: q.Get("greeting_id")}
	out, err := a.store.ListPronunciations(r.Context(), sc, q.Get("all") == "1")
	if err != nil {
		return err
	}
	return writeJSON(w, out)
}

func (a *API) savePronunciation(w http.ResponseWriter, r *http.Request) error {
	var p models.Pronunciation
	if err := readJSON(r, &p); err != nil {
		return err
	}
	p.ID = r.PathValue("id")
	if err := a.store.SavePronunciation(r.Context(), &p); err != nil {
		return err
	}
	return writeJSON(w, p)
}

func (a *API) deletePronunciation(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeletePronunciation(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- AI suggestions ---------------------------------------------------------------------------

type suggestRequest struct {
	suggest.Input
	Provider   string `json:"provider"`
	CustomerID string `json:"customer_id"`
	ProjectID  string `json:"project_id"`
	GreetingID string `json:"greeting_id"` // drafting for an existing greeting: its own pronunciations apply too
}

// suggestTimeout bounds one drafting call. Reasoning models can take several minutes.
const suggestTimeout = 10 * time.Minute

// prepareSuggest reads a drafting request and resolves its customer and LLM.
func (a *API) prepareSuggest(r *http.Request) (suggestRequest, llm.Adapter, error) {
	var in suggestRequest
	if err := readJSON(r, &in); err != nil {
		return in, nil, err
	}
	if in.CustomerID != "" {
		c, err := a.store.GetCustomer(r.Context(), in.CustomerID)
		if err != nil {
			return in, nil, err
		}
		if in.CompanyName == "" {
			in.CompanyName = c.Name
		}
		if in.Profile == (models.Profile{}) {
			in.Profile = c.Profile.V
		}
	}
	if in.GreetingID != "" {
		// The greeting's saved values are what the voice reads; values the client sends win.
		saved, err := a.store.GreetingVariables(r.Context(), in.GreetingID)
		if err != nil {
			return in, nil, err
		}
		for k, v := range in.Variables {
			saved[k] = v
		}
		in.Variables = saved
	}
	if strings.TrimSpace(in.CompanyName) == "" {
		return in, nil, fmt.Errorf("%w: company name is required", store.ErrInvalid)
	}
	ad, err := a.store.LLMAdapter(r.Context(), in.Provider)
	if err != nil {
		return in, nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	if in.WritingRules, err = a.store.WritingRulesFor(r.Context(), in.TTSProvider); err != nil {
		return in, nil, err
	}
	prons, err := a.store.PronunciationsFor(r.Context(), store.PronScope{CustomerID: in.CustomerID, ProjectID: in.ProjectID, GreetingID: in.GreetingID})
	if err != nil {
		return in, nil, err
	}
	for _, p := range prons {
		in.Pronunciations = append(in.Pronunciations, script.Rule{Word: p.Word, SayAs: p.SayAs, MatchCase: p.MatchCase})
	}
	return in, ad, nil
}

func (a *API) suggest(w http.ResponseWriter, r *http.Request) error {
	in, ad, err := a.prepareSuggest(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), suggestTimeout)
	defer cancel()
	out, err := a.runSuggest(ctx, ad, in, nil)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	return writeJSON(w, out)
}

// runSuggest drafts and logs the call, so slow or failed drafts show up in the server log.
func (a *API) runSuggest(ctx context.Context, ad llm.Adapter, in suggestRequest, onEvent func(llm.Event)) (suggest.Result, error) {
	start := time.Now()
	log.Printf("suggest: provider=%s tts=%s types=%v variants=%d fix=%v rules=%d pronunciations=%d started",
		in.Provider, in.TTSProvider, in.Types, in.Variants, in.FixForSpeech, len(in.WritingRules), len(in.Pronunciations))
	out, err := suggest.Generate(ctx, ad, in.Input, onEvent)
	if errors.Is(err, context.DeadlineExceeded) {
		err = fmt.Errorf("the AI writer took longer than %s and was stopped", suggestTimeout)
	}
	if err != nil {
		log.Printf("suggest: provider=%s failed after %s: %v", in.Provider, time.Since(start).Round(time.Second), err)
		return out, err
	}
	log.Printf("suggest: provider=%s done in %s, %d drafts, %d variable pronunciations", in.Provider, time.Since(start).Round(time.Second), len(out.Suggestions), len(out.Pronunciations))
	return out, nil
}

// suggestStream drafts like suggest but streams progress as newline-delimited JSON:
// {"type":"thinking"|"text","text":...} as the model writes, {"type":"ping","elapsed":s}
// every few seconds, then {"type":"done","suggestions":[...],"pronunciations":[...]} or {"type":"error","error":...}.
func (a *API) suggestStream(w http.ResponseWriter, r *http.Request) error {
	in, ad, err := a.prepareSuggest(r)
	if err != nil {
		return err
	}
	st := startStream(w)
	defer st.close()
	ctx, cancel := context.WithTimeout(r.Context(), suggestTimeout)
	defer cancel()
	out, err := a.runSuggest(ctx, ad, in, func(e llm.Event) { st.send(e) })
	if err != nil {
		st.send(map[string]any{"type": "error", "error": err.Error()})
		return nil
	}
	st.send(map[string]any{"type": "done", "suggestions": out.Suggestions, "pronunciations": out.Pronunciations})
	return nil
}

// stream writes newline-delimited JSON as it happens, with a ping every few seconds
// so proxies keep a quiet connection open while a model thinks.
type stream struct {
	mu     sync.Mutex
	enc    *json.Encoder
	rc     *http.ResponseController
	start  time.Time
	stop   chan struct{}
	closed bool
}

func startStream(w http.ResponseWriter) *stream {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // tell nginx not to buffer
	w.WriteHeader(http.StatusOK)
	st := &stream{enc: json.NewEncoder(w), rc: http.NewResponseController(w), start: time.Now(), stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-st.stop:
				return
			case <-t.C:
				st.send(map[string]any{"type": "ping", "elapsed": int(time.Since(st.start).Seconds())})
			}
		}
	}()
	return st
}

func (st *stream) send(v any) {
	st.mu.Lock()
	defer st.mu.Unlock()
	// Never write once the handler has returned.
	if !st.closed && st.enc.Encode(v) == nil {
		_ = st.rc.Flush()
	}
}

func (st *stream) close() {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.closed {
		st.closed = true
		close(st.stop)
	}
}

func (a *API) parse(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Script string `json:"script"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	return writeJSON(w, script.Parse(in.Script))
}

// ---- greetings ----------------------------------------------------------------------------------

func (a *API) listGreetings(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	g, err := a.store.ListGreetings(r.Context(), store.GreetingFilter{CustomerID: q.Get("customer_id"), ProjectID: q.Get("project_id"), Tag: q.Get("tag")})
	if err != nil {
		return err
	}
	return writeJSON(w, g)
}

func (a *API) listTags(w http.ResponseWriter, r *http.Request) error {
	t, err := a.store.Tags(r.Context(), r.URL.Query().Get("customer_id"))
	if err != nil {
		return err
	}
	return writeJSON(w, t)
}

func (a *API) getGreeting(w http.ResponseWriter, r *http.Request) error {
	g, err := a.store.GreetingView(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, g)
}

func (a *API) greetingTimeline(w http.ResponseWriter, r *http.Request) error {
	t, err := a.store.Timeline(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, t)
}

func (a *API) createGreeting(w http.ResponseWriter, r *http.Request) error {
	var in store.GreetingInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err := a.store.CreateGreeting(r.Context(), in, uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

// createGreetings creates several greetings at once (from the new-project wizard)
// and optionally queues their audio.
func (a *API) createGreetings(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Greetings []store.GreetingInput `json:"greetings"`
		Generate  bool                  `json:"generate"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	ids := []string{}
	for _, g := range in.Greetings {
		id, err := a.store.CreateGreeting(r.Context(), g, uid(r))
		if err != nil {
			return err
		}
		ids = append(ids, id)
		if in.Generate {
			if _, err := a.store.Enqueue(r.Context(), id, nil, true, uid(r)); err != nil {
				return err
			}
		}
	}
	if in.Generate {
		a.worker.Kick()
	}
	return writeJSON(w, map[string]any{"ids": ids})
}

func (a *API) respondGreeting(w http.ResponseWriter, r *http.Request, id string) error {
	g, err := a.store.GreetingView(r.Context(), id)
	if err != nil {
		return err
	}
	return writeJSON(w, g)
}

func (a *API) updateGreeting(w http.ResponseWriter, r *http.Request) error {
	var in store.GreetingInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := a.store.UpdateGreeting(r.Context(), r.PathValue("id"), in, uid(r)); err != nil {
		return err
	}
	return a.respondGreeting(w, r, r.PathValue("id"))
}

func (a *API) deleteGreeting(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteGreeting(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (a *API) duplicateGreeting(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name       string  `json:"name"`
		CustomerID *string `json:"customer_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id, err := a.store.DuplicateGreeting(r.Context(), r.PathValue("id"), in.Name, in.CustomerID, uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

// generate queues takes. scope: "needed" (default: empty, stale, failed), "all", or "section".
func (a *API) generate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Scope   string   `json:"scope"`
		Section *int     `json:"section"`
		Blocks  []string `json:"blocks"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	var blocks []string
	if in.Section != nil || len(in.Blocks) > 0 {
		blocks = append([]string{}, in.Blocks...)
		if in.Section != nil {
			v, err := a.store.GreetingView(r.Context(), id)
			if err != nil {
				return err
			}
			for _, s := range v.Sections {
				if s.Index == *in.Section {
					for _, b := range s.Blocks {
						blocks = append(blocks, b.ID)
					}
				}
			}
		}
	}
	n, err := a.store.Enqueue(r.Context(), id, blocks, in.Scope != "all", uid(r))
	if err != nil {
		return err
	}
	a.worker.Kick()
	return writeJSON(w, map[string]int{"queued": n})
}

func (a *API) greetingAudio(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	section := -1
	if s := q.Get("section"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("%w: bad section", store.ErrInvalid)
		}
		section = v
	}
	id := r.PathValue("id")
	if split := q.Get("split"); split != "" {
		return a.splitExport(w, r, id, split, q.Get("format"))
	}
	pcm, settings, err := a.store.Assemble(r.Context(), id, section)
	if err != nil {
		return err
	}
	format := q.Get("format")
	if format == "" || format == "preview" {
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Cache-Control", "no-store")
		serveBytes(w, r, audio.WAV(pcm))
		return nil
	}
	fm, ok := audio.FormatByID(format)
	if !ok {
		return fmt.Errorf("%w: unknown format %q", store.ErrInvalid, format)
	}
	data, err := a.ffmpeg.Export(r.Context(), pcm, fm, settings.Normalize)
	if err != nil {
		return err
	}
	name := a.store.GreetingName(r.Context(), id)
	if section >= 0 {
		name += "-section-" + strconv.Itoa(section+1)
	}
	w.Header().Set("Content-Type", fm.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename(name+"-"+fm.ID, fm.Ext)))
	serveBytes(w, r, data)
	return nil
}

// splitExport sends a zip with one file per block, section or part, plus an
// index.csv mapping each file to its section and script text.
func (a *API) splitExport(w http.ResponseWriter, r *http.Request, id, by, format string) error {
	if by != "block" && by != "section" && by != "part" {
		return fmt.Errorf("%w: split must be block, section or part", store.ErrInvalid)
	}
	fm, ok := audio.FormatByID(format)
	if !ok {
		return fmt.Errorf("%w: pick an export format", store.ErrInvalid)
	}
	files, settings, err := a.store.SplitExport(r.Context(), id, by)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("%w: nothing to export yet", store.ErrInvalid)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	index := [][]string{{"file", "section", "text", "duration_ms"}}
	for _, f := range files {
		data, err := a.ffmpeg.Export(r.Context(), f.PCM, fm, settings.Normalize)
		if err != nil {
			return err
		}
		name := f.Name + "." + fm.Ext
		// Audio is already compressed or tiny; store it rather than deflate.
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: time.Now()})
		if err != nil {
			return err
		}
		if _, err := fw.Write(data); err != nil {
			return err
		}
		index = append(index, []string{name, f.Section, f.Text, strconv.Itoa(audio.DurationMs(f.PCM))})
	}
	iw, err := zw.Create("index.csv")
	if err != nil {
		return err
	}
	cw := csv.NewWriter(iw)
	cw.WriteAll(index)
	if err := zw.Close(); err != nil {
		return err
	}
	name := a.store.GreetingName(r.Context(), id) + "-" + by + "s-" + fm.ID
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename(name, "zip")))
	serveBytes(w, r, buf.Bytes())
	return nil
}

// blockAudio downloads one block's current recording in an export format.
func (a *API) blockAudio(w http.ResponseWriter, r *http.Request) error {
	fm, ok := audio.FormatByID(r.URL.Query().Get("format"))
	if !ok {
		return fmt.Errorf("%w: pick an export format", store.ErrInvalid)
	}
	f, greeting, settings, err := a.store.BlockExport(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	data, err := a.ffmpeg.Export(r.Context(), f.PCM, fm, settings.Normalize)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", fm.ContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename(greeting+"-"+f.Name+"-"+fm.ID, fm.Ext)))
	serveBytes(w, r, data)
	return nil
}

// ---- blocks & takes ----------------------------------------------------------------------------------

func (a *API) listRevisions(w http.ResponseWriter, r *http.Request) error {
	revs, err := a.store.ListRevisions(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return writeJSON(w, revs)
}

func (a *API) restoreRevision(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BaseVersion *int `json:"base_version"`
		Timeline    bool `json:"timeline"` // everything on the timeline, not just the script
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	restore := a.store.RestoreRevision
	if in.Timeline {
		restore = a.store.RestoreTimeline
	}
	if err := restore(r.Context(), id, r.PathValue("rev"), in.BaseVersion, uid(r)); err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

func (a *API) labelRevision(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Label string `json:"label"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	rev, err := a.store.LabelRevision(r.Context(), r.PathValue("id"), r.PathValue("rev"), in.Label)
	if err != nil {
		return err
	}
	return writeJSON(w, rev)
}

func (a *API) editBlock(w http.ResponseWriter, r *http.Request) error {
	var in store.BlockEdit
	if err := readJSON(r, &in); err != nil {
		return err
	}
	gid, err := a.store.EditBlock(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

// insertClip places a kept file in the greeting as an [audio: …] block.
func (a *API) insertClip(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		FileID string       `json:"file_id"`
		At     store.Anchor `json:"at"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if err := a.store.InsertClip(r.Context(), id, in.FileID, in.At, uid(r)); err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

// Tracks under the voice.

func (a *API) addLayer(w http.ResponseWriter, r *http.Request) error {
	var in store.LayerInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if _, err := a.store.AddLayer(r.Context(), id, in, uid(r)); err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

func (a *API) updateLayer(w http.ResponseWriter, r *http.Request) error {
	var in store.LayerInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	gid, err := a.store.UpdateLayer(r.Context(), r.PathValue("id"), in, uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

func (a *API) deleteLayer(w http.ResponseWriter, r *http.Request) error {
	gid, err := a.store.DeleteLayer(r.Context(), r.PathValue("id"), uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

// Splits: where the greeting is cut into separate files.

func (a *API) addSplit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AtMs int `json:"at_ms"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if err := a.store.AddSplit(r.Context(), id, in.AtMs, uid(r)); err != nil {
		return err
	}
	return a.respondGreeting(w, r, id)
}

func (a *API) moveSplit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AtMs int `json:"at_ms"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	gid, err := a.store.MoveSplit(r.Context(), r.PathValue("id"), in.AtMs, uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

func (a *API) deleteSplit(w http.ResponseWriter, r *http.Request) error {
	gid, err := a.store.DeleteSplit(r.Context(), r.PathValue("id"), uid(r))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

func (a *API) generateBlock(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	gid, err := a.store.BlockGreetingID(r.Context(), id)
	if err != nil {
		return err
	}
	n, err := a.store.Enqueue(r.Context(), gid, []string{id}, false, uid(r))
	if err != nil {
		return err
	}
	a.worker.Kick()
	return writeJSON(w, map[string]int{"queued": n})
}

func (a *API) setCurrent(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		TakeID string `json:"take_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if err := a.store.SetCurrentTake(r.Context(), r.PathValue("id"), in.TakeID); err != nil {
		return err
	}
	gid, err := a.store.BlockGreetingID(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

func (a *API) upload(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		return fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		return fmt.Errorf("%w: missing file", store.ErrInvalid)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		return err
	}
	pcm, err := a.ffmpeg.Decode(r.Context(), data, 0)
	if err != nil {
		return fmt.Errorf("%w: could not read that audio file: %v", store.ErrInvalid, err)
	}
	id := r.PathValue("id")
	if err := a.store.AddUploadedTake(r.Context(), id, hdr.Filename, pcm, uid(r)); err != nil {
		return err
	}
	gid, err := a.store.BlockGreetingID(r.Context(), id)
	if err != nil {
		return err
	}
	return a.respondGreeting(w, r, gid)
}

func (a *API) takeAudio(w http.ResponseWriter, r *http.Request) error {
	pcm, err := a.store.TakePCM(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	serveBytes(w, r, audio.WAV(pcm))
	return nil
}

func (a *API) deleteTake(w http.ResponseWriter, r *http.Request) error {
	if err := a.store.DeleteTake(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
