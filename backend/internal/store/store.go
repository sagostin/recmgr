// Package store is the data layer: customers, greetings, blocks, takes and providers.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"recording-manager/internal/audio"
	"recording-manager/internal/config"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
	"recording-manager/internal/tts"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid")
	ErrConflict = errors.New("conflict")
	ErrExpired  = errors.New("expired")
)

type Store struct {
	db      *gorm.DB
	cfg     config.Config
	voices  sync.Map
	decode  Decoder
	samples singleflight.Group // one synthesis per sample key at a time
}

var forUpdate = clause.Locking{Strength: "UPDATE"}

func New(db *gorm.DB, cfg config.Config) *Store { return &Store{db: db, cfg: cfg} }

func notFound(err error, what string) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("%s %w", what, ErrNotFound)
	}
	return err
}

// ---- Customers -------------------------------------------------------------------

type CustomerView struct {
	models.Customer
	GreetingCount int64 `json:"greeting_count"`
}

func (s *Store) ListCustomers(ctx context.Context) ([]CustomerView, error) {
	var out []CustomerView
	err := s.db.WithContext(ctx).Model(&models.Customer{}).
		Select("customers.*, (SELECT count(*) FROM greetings g WHERE g.customer_id = customers.id) AS greeting_count").
		Order("lower(name)").Scan(&out).Error
	return out, err
}

func (s *Store) GetCustomer(ctx context.Context, id string) (models.Customer, error) {
	var c models.Customer
	err := s.db.WithContext(ctx).First(&c, "id = ?", id).Error
	return c, notFound(err, "customer")
}

func (s *Store) SaveCustomer(ctx context.Context, c *models.Customer, userID string) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if c.ID == "" {
		c.ID = uuid.NewString()
		c.CreatedBy = &userID
		return s.db.WithContext(ctx).Create(c).Error
	}
	res := s.db.WithContext(ctx).Model(c).Select("name", "reference", "profile", "updated_at").Updates(c)
	if res.Error == nil && res.RowsAffected == 0 {
		return fmt.Errorf("customer %w", ErrNotFound)
	}
	return res.Error
}

func (s *Store) DeleteCustomer(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.Customer{}, "id = ?", id).Error
}

// ---- Spec: what a take would be generated from -----------------------------------------

type Spec struct {
	Provider     string  `json:"provider"`
	Voice        string  `json:"voice"`
	Text         string  `json:"text"`
	Speed        float64 `json:"speed"`
	Model        string  `json:"model"`
	Instructions string  `json:"instructions"`
}

func (s Spec) Hash() string {
	b, _ := json.Marshal(s)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

type providerIndex map[string]models.Provider

func (s *Store) providerIndex(ctx context.Context) (providerIndex, error) {
	var rows []models.Provider
	if err := s.db.WithContext(ctx).Where("kind = ?", models.KindTTS).Find(&rows).Error; err != nil {
		return nil, err
	}
	idx := providerIndex{}
	for _, r := range rows {
		idx[r.ID] = r
	}
	return idx, nil
}

func (pi providerIndex) defaultVoice(id string) string {
	p, ok := pi[id]
	if !ok {
		return ""
	}
	if v := p.Options.V["default_voice"]; v != "" {
		return v
	}
	t, _ := tts.TypeByID(p.Type)
	return t.DefaultVoice
}

// problem says why a provider can't record right now, or "" when it can.
func (pi providerIndex) problem(id string) string {
	if id == "" {
		return "Choose a voice provider for this greeting first."
	}
	p, ok := pi[id]
	if !ok {
		return fmt.Sprintf("The voice provider %q has been removed. Choose another provider, then regenerate.", id)
	}
	if !p.Enabled {
		return fmt.Sprintf("The voice provider %q is turned off. Turn it back on in Providers, or choose another one.", p.Label)
	}
	t, ok := tts.TypeByID(p.Type)
	if !ok {
		return fmt.Sprintf("The voice provider %q has an unknown type %q.", p.Label, p.Type)
	}
	if t.NeedsKey && p.APIKey == "" {
		return fmt.Sprintf("The voice provider %q has no API key. Add one in Providers.", p.Label)
	}
	return ""
}

func effectiveSpec(g *models.Greeting, b *models.Block, pi providerIndex, pr *script.Pronouncer) Spec {
	st := g.Settings.V
	sp := Spec{Provider: g.Provider, Voice: g.Voice, Speed: st.Speed, Instructions: st.Instructions}
	if b.Provider != "" && b.Provider != g.Provider {
		sp.Provider, sp.Voice = b.Provider, pi.defaultVoice(b.Provider)
	}
	if sp.Voice == "" {
		sp.Voice = pi.defaultVoice(sp.Provider)
	}
	if b.Voice != "" {
		sp.Voice = b.Voice
	}
	if b.Speed != nil {
		sp.Speed = *b.Speed
	}
	if sp.Speed <= 0 {
		sp.Speed = 1
	}
	if b.Style != "" {
		sp.Instructions = b.Style
	}
	if p, ok := pi[sp.Provider]; ok {
		sp.Model = p.Model
	}
	if st.Model != "" && sp.Provider == g.Provider {
		sp.Model = st.Model
	}
	// Variables first, so pronunciations also apply to the values they bring in.
	sp.Text = pr.Apply(script.ApplyVariables(b.Text, g.Variables.V))
	return sp
}

// ---- Greeting views --------------------------------------------------------------------

const (
	StatePause      = "pause"
	StateEmpty      = "empty"
	StateGenerating = "generating"
	StateFailed     = "failed"
	StateStale      = "stale"
	StateReady      = "ready"
)

type BlockView struct {
	models.Block
	State      string        `json:"state"`
	Spec       Spec          `json:"spec"`
	LastError  string        `json:"last_error,omitempty"` // the latest attempt failed, even if older audio is still kept
	Problem    string        `json:"problem,omitempty"`    // why it can't be generated now (provider removed, off, no key)
	Unresolved []string      `json:"unresolved,omitempty"`
	DurationMs int           `json:"duration_ms"`
	FileID     string        `json:"file_id,omitempty"` // clips: the kept file it plays
	Takes      []models.Take `json:"takes"`
}

type SectionView struct {
	Index      int         `json:"index"`
	Title      string      `json:"title"`
	DurationMs int         `json:"duration_ms"`
	Blocks     []BlockView `json:"blocks"`
}

type Summary struct {
	Speech     int `json:"speech"`
	Ready      int `json:"ready"`
	Stale      int `json:"stale"`
	Generating int `json:"generating"`
	Failed     int `json:"failed"`
	Empty      int `json:"empty"`
	Errors     int `json:"errors"`   // speech blocks whose latest attempt failed, kept audio or not
	Problems   int `json:"problems"` // speech blocks that can't be generated as set up
	DurationMs int `json:"duration_ms"`
}

type GreetingView struct {
	models.Greeting
	CustomerName  string        `json:"customer_name"`
	ProjectName   string        `json:"project_name"`
	CreatedByName string        `json:"created_by_name"`
	UpdatedByName string        `json:"updated_by_name"`
	Sections      []SectionView `json:"sections"`
	Summary       Summary       `json:"summary"`
	Splits        int           `json:"splits"` // points it is cut into files at
	// SpokenVariables says how the voice reads each variable value that a pronunciation changes.
	SpokenVariables map[string]string `json:"spoken_variables"`
}

func (s *Store) getGreeting(ctx context.Context, id string) (*models.Greeting, error) {
	var g models.Greeting
	if err := s.db.WithContext(ctx).First(&g, "id = ?", id).Error; err != nil {
		return nil, notFound(err, "greeting")
	}
	return &g, nil
}

func (s *Store) GreetingView(ctx context.Context, id string) (*GreetingView, error) {
	g, err := s.getGreeting(ctx, id)
	if err != nil {
		return nil, err
	}
	var blocks []models.Block
	if err := s.db.WithContext(ctx).Where("greeting_id = ?", id).Order("section_index, position").Find(&blocks).Error; err != nil {
		return nil, err
	}
	ids := make([]string, len(blocks))
	for i, b := range blocks {
		ids[i] = b.ID
	}
	var takes []models.Take
	if len(ids) > 0 {
		if err := s.db.WithContext(ctx).Where("block_id IN ?", ids).Order("created_at DESC").Find(&takes).Error; err != nil {
			return nil, err
		}
	}
	pi, err := s.providerIndex(ctx)
	if err != nil {
		return nil, err
	}
	pr, err := s.pronouncer(ctx, g)
	if err != nil {
		return nil, err
	}

	files, err := s.clipFiles(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, err
	}
	var splits int64
	if err := s.db.WithContext(ctx).Model(&models.Split{}).Where("greeting_id = ?", id).Count(&splits).Error; err != nil {
		return nil, err
	}
	names := s.userNames(ctx)
	for i := range takes {
		takes[i].CreatedByName = nameOf(names, takes[i].CreatedBy)
	}
	byBlock := map[string][]models.Take{}
	for _, t := range takes {
		byBlock[t.BlockID] = append(byBlock[t.BlockID], t)
	}
	v := &GreetingView{Greeting: *g, Sections: []SectionView{}, Splits: int(splits),
		CreatedByName: nameOf(names, g.CreatedBy), UpdatedByName: nameOf(names, g.UpdatedBy),
		SpokenVariables: spokenVariables(g.Variables.V, pr)}
	if g.CustomerID != nil {
		var c models.Customer
		if s.db.WithContext(ctx).Select("name").First(&c, "id = ?", *g.CustomerID).Error == nil {
			v.CustomerName = c.Name
		}
	}
	if g.ProjectID != nil {
		var p models.Project
		if s.db.WithContext(ctx).Select("name").First(&p, "id = ?", *g.ProjectID).Error == nil {
			v.ProjectName = p.Name
		}
	}
	// Lengths add up the way audio.Assemble joins the audio: trimmed speech,
	// pauses, and the gap between back-to-back blocks. A section is exported on
	// its own, so it doesn't count the gap that leads into it.
	var prev *BlockView
	gapMs := g.Settings.V.GapMs
	for _, b := range blocks {
		bv := BlockView{Block: b, Takes: byBlock[b.ID]}
		if bv.Takes == nil {
			bv.Takes = []models.Take{}
		}
		evaluate(g, &bv, pi, pr, files)
		gap := 0
		if gapMs > 0 && prev != nil && audible(prev.Kind) && prev.DurationMs > 0 && audible(b.Kind) && bv.DurationMs > 0 {
			gap = gapMs
		}
		if n := len(v.Sections); n == 0 || v.Sections[n-1].Index != b.SectionIndex {
			v.Sections = append(v.Sections, SectionView{Index: b.SectionIndex, Title: b.SectionTitle})
		} else {
			v.Sections[n-1].DurationMs += gap
		}
		sec := &v.Sections[len(v.Sections)-1]
		sec.Blocks = append(sec.Blocks, bv)
		sec.DurationMs += bv.DurationMs
		prev = &sec.Blocks[len(sec.Blocks)-1]

		sum := &v.Summary
		sum.DurationMs += bv.DurationMs + gap
		if b.Kind == script.KindSpeech {
			sum.Speech++
			if bv.LastError != "" {
				sum.Errors++
			}
			if bv.Problem != "" {
				sum.Problems++
			}
			switch bv.State {
			case StateReady:
				sum.Ready++
			case StateStale:
				sum.Stale++
			case StateGenerating:
				sum.Generating++
			case StateFailed:
				sum.Failed++
			default:
				sum.Empty++
			}
		}
	}
	if st := g.Settings.V; v.Summary.DurationMs > 0 {
		v.Summary.DurationMs += max(0, st.LeadInMs) + max(0, st.TailMs)
	}
	return v, nil
}

func evaluate(g *models.Greeting, bv *BlockView, pi providerIndex, pr *script.Pronouncer, files map[string]models.File) {
	if bv.Kind == script.KindPause {
		bv.State, bv.DurationMs = StatePause, bv.PauseMs
		return
	}
	if bv.Kind == script.KindClip {
		if f, ok := files[bv.Text]; ok {
			bv.State, bv.FileID, bv.DurationMs = StateReady, f.ID, cutLength(f.DurationMs, bv.Block)
		} else {
			bv.State, bv.LastError = StateFailed, fmt.Sprintf("No kept audio named %q", bv.Text)
		}
		return
	}
	bv.Spec = effectiveSpec(g, &bv.Block, pi, pr)
	bv.Problem = pi.problem(bv.Spec.Provider)
	bv.Unresolved = script.UnresolvedVariables(bv.Text, g.Variables.V)
	var current *models.Take
	for i := range bv.Takes {
		if bv.CurrentTakeID != nil && bv.Takes[i].ID == *bv.CurrentTakeID {
			current = &bv.Takes[i]
		}
	}
	if current != nil {
		bv.DurationMs = current.DurationMs
		if g.Settings.V.TrimSilence && current.TrimmedMs > 0 {
			bv.DurationMs = current.TrimmedMs
		}
		bv.DurationMs = cutLength(bv.DurationMs, bv.Block)
	}
	if len(bv.Takes) > 0 {
		latest := bv.Takes[0]
		switch latest.Status {
		case models.TakePending, models.TakeProcessing:
			bv.State = StateGenerating
			return
		case models.TakeFailed:
			bv.LastError = latest.Error
		}
	}
	switch {
	case current == nil && bv.LastError != "":
		bv.State = StateFailed
	case current == nil:
		bv.State = StateEmpty
	case current.Provider != "upload" && current.SpecHash != bv.Spec.Hash():
		bv.State = StateStale
	default:
		bv.State = StateReady
	}
}

type GreetingListItem struct {
	ID            string    `json:"id"`
	CustomerID    *string   `json:"customer_id"`
	CustomerName  string    `json:"customer_name"`
	ProjectID     *string   `json:"project_id"`
	ProjectName   string    `json:"project_name"`
	Name          string    `json:"name"`
	Tags          tagList   `json:"tags"`
	Provider      string    `json:"provider"`
	Voice         string    `json:"voice"`
	SpeechBlocks  int       `json:"speech_blocks"`
	Recorded      int       `json:"recorded"`
	Generating    int       `json:"generating"`
	UpdatedAt     time.Time `json:"updated_at"`
	UpdatedByName string    `json:"updated_by_name"`
}

// GreetingFilter narrows ListGreetings. CustomerID and ProjectID take "none" for unset.
type GreetingFilter struct {
	CustomerID, ProjectID, Tag string
}

func (s *Store) ListGreetings(ctx context.Context, f GreetingFilter) ([]GreetingListItem, error) {
	customerID, tag := f.CustomerID, f.Tag
	q := s.db.WithContext(ctx).Table("greetings g").
		Select(`g.id, g.customer_id, COALESCE(c.name, '') AS customer_name, g.project_id, COALESCE(p.name, '') AS project_name, g.name, g.tags, g.provider, g.voice, g.updated_at, COALESCE(u.name, '') AS updated_by_name,
			(SELECT count(*) FROM blocks b WHERE b.greeting_id = g.id AND b.deleted_at IS NULL AND b.kind = 'speech') AS speech_blocks,
			(SELECT count(*) FROM blocks b WHERE b.greeting_id = g.id AND b.deleted_at IS NULL AND b.kind = 'speech' AND b.current_take_id IS NOT NULL) AS recorded,
			(SELECT count(*) FROM takes t JOIN blocks b ON b.id = t.block_id WHERE b.greeting_id = g.id AND b.deleted_at IS NULL AND t.status IN ('pending','processing')) AS generating`).
		Joins("LEFT JOIN customers c ON c.id = g.customer_id").
		Joins("LEFT JOIN projects p ON p.id = g.project_id").
		Joins("LEFT JOIN users u ON u.id = g.updated_by").
		Order("g.updated_at DESC")
	switch customerID {
	case "":
	case "none":
		q = q.Where("g.customer_id IS NULL")
	default:
		q = q.Where("g.customer_id = ?", customerID)
	}
	switch f.ProjectID {
	case "":
	case "none":
		q = q.Where("g.project_id IS NULL")
	default:
		q = q.Where("g.project_id = ?", f.ProjectID)
	}
	if tag != "" {
		q = q.Where("g.tags @> jsonb_build_array(?::text)", strings.ToLower(tag))
	}
	out := []GreetingListItem{}
	return out, q.Scan(&out).Error
}

type GreetingInput struct {
	CustomerID *string            `json:"customer_id"`
	ProjectID  *string            `json:"project_id"`
	Name       *string            `json:"name"`
	Tags       *[]string          `json:"tags"`
	Script     *string            `json:"script"`
	Provider   *string            `json:"provider"`
	Voice      *string            `json:"voice"`
	Settings   *models.Settings   `json:"settings"`
	Variables  *map[string]string `json:"variables"`
	// BaseVersion is the script version the client edited. If someone else has
	// saved a newer script since, the save is refused with a ConflictError.
	BaseVersion *int `json:"base_version"`
}

// ConflictError reports that another user changed the script first.
type ConflictError struct {
	Version       int
	UpdatedByName string
}

func (e *ConflictError) Error() string {
	who := e.UpdatedByName
	if who == "" {
		who = "Someone else"
	}
	return who + " changed this script while you were editing"
}

func (s *Store) CreateGreeting(ctx context.Context, in GreetingInput, userID string) (string, error) {
	g := models.Greeting{ID: uuid.NewString(), Tags: models.JSONB[[]string]{V: []string{}}, Version: 1, CreatedBy: &userID, UpdatedBy: &userID,
		Settings: models.JSONB[models.Settings]{V: models.DefaultSettings()}}
	g.Variables.V = map[string]string{}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalid)
	}
	applyGreetingInput(&g, in)
	if g.Provider == "" {
		g.Provider = "local"
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := placeGreeting(tx, &g, in.CustomerID, in.ProjectID); err != nil {
			return err
		}
		if err := fillMissingVariables(tx, &g); err != nil {
			return err
		}
		if err := tx.Create(&g).Error; err != nil {
			return err
		}
		if err := s.saveScript(tx, &g, g.Script, false, userID); err != nil {
			return err
		}
		return s.record(tx, &g, models.RevCreated, "", nil, userID)
	})
	return g.ID, err
}

func applyGreetingInput(g *models.Greeting, in GreetingInput) {
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		g.Name = strings.TrimSpace(*in.Name)
	}
	if in.Tags != nil {
		g.Tags.V = NormalizeTags(*in.Tags)
	}
	if in.Script != nil {
		g.Script = *in.Script
	}
	if in.Provider != nil {
		g.Provider = *in.Provider
	}
	if in.Voice != nil {
		g.Voice = *in.Voice
	}
	if in.Settings != nil {
		g.Settings.V = *in.Settings
	}
	if in.Variables != nil {
		g.Variables.V = *in.Variables
	}
}

func (s *Store) UpdateGreeting(ctx context.Context, id string, in GreetingInput, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", id).Error; err != nil {
			return notFound(err, "greeting")
		}
		scriptChanged := in.Script != nil && *in.Script != g.Script
		before := g.Settings.V
		if scriptChanged && in.BaseVersion != nil && *in.BaseVersion != g.Version {
			return &ConflictError{Version: g.Version, UpdatedByName: nameOf(s.userNames(ctx), g.UpdatedBy)}
		}
		applyGreetingInput(&g, in)
		if err := placeGreeting(tx, &g, in.CustomerID, in.ProjectID); err != nil {
			return err
		}
		if err := fillMissingVariables(tx, &g); err != nil {
			return err
		}
		g.UpdatedBy = &userID
		if err := tx.Model(&g).Select("customer_id", "project_id", "name", "tags", "provider", "voice", "settings", "variables", "updated_by", "updated_at").Updates(&g).Error; err != nil {
			return err
		}
		if in.Script != nil {
			if err := s.saveScript(tx, &g, *in.Script, scriptChanged, userID); err != nil {
				return err
			}
		}
		// The time around the voice is set on the timeline.
		after := g.Settings.V
		after.LeadInMs, after.TailMs = before.LeadInMs, before.TailMs
		if !scriptChanged && g.Settings.V != before && after == before {
			return s.record(tx, &g, models.RevTimeline, "Changed the time around the voice", nil, userID)
		}
		return s.record(tx, &g, models.RevEdit, "", nil, userID)
	})
}

func (s *Store) DeleteGreeting(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.Greeting{}, "id = ?", id).Error
}

// ---- Script <-> blocks ----------------------------------------------------------------

func blockKey(kind, text string, pauseMs int, provider, voice string, speed *float64, style string) string {
	sp := ""
	if speed != nil {
		sp = fmt.Sprint(*speed)
	}
	return strings.Join([]string{kind, text, fmt.Sprint(pauseMs), provider, voice, sp, style}, "\x1f")
}

// saveScript re-parses the script and reconciles blocks so unchanged blocks keep
// their recordings. Matching is first by identical content, then by position
// (an edited block keeps its take history and shows as stale).
func (s *Store) saveScript(tx *gorm.DB, g *models.Greeting, src string, bump bool, userID string) error {
	sections := script.Parse(src)
	var existing []models.Block
	if err := tx.Where("greeting_id = ?", g.ID).Order("section_index, position").Find(&existing).Error; err != nil {
		return err
	}
	pool := map[string][]int{}
	pos := map[[2]int]int{}
	for i, b := range existing {
		k := blockKey(b.Kind, b.Text, b.PauseMs, b.Provider, b.Voice, b.Speed, b.Style)
		pool[k] = append(pool[k], i)
		pos[[2]int{b.SectionIndex, b.Position}] = i
	}
	claimed := make([]bool, len(existing))

	type placement struct {
		sec, pos int
		title    string
		b        script.Block
		idx      int
	}
	var plan []placement
	for si, sec := range sections {
		for pi, b := range sec.Blocks {
			p := placement{sec: si, pos: pi, title: sec.Title, b: b, idx: -1}
			k := blockKey(b.Kind, b.Text, b.PauseMs, b.Provider, b.Voice, b.Speed, b.Style)
			if q := pool[k]; len(q) > 0 {
				p.idx, pool[k] = q[0], q[1:]
				claimed[p.idx] = true
			}
			plan = append(plan, p)
		}
	}
	for i := range plan {
		if plan[i].idx >= 0 {
			continue
		}
		if e, ok := pos[[2]int{plan[i].sec, plan[i].pos}]; ok && !claimed[e] && existing[e].Kind == plan[i].b.Kind {
			plan[i].idx = e
			claimed[e] = true
		}
	}
	var drop []string
	for i, c := range claimed {
		if !c {
			drop = append(drop, existing[i].ID)
		}
	}
	if err := dropBlocks(tx, g.ID, drop); err != nil {
		return err
	}
	for _, p := range plan {
		fields := map[string]any{
			"section_index": p.sec, "section_title": p.title, "position": p.pos, "kind": p.b.Kind,
			"text": p.b.Text, "pause_ms": p.b.PauseMs, "provider": p.b.Provider, "voice": p.b.Voice,
			"speed": p.b.Speed, "style": p.b.Style,
		}
		if p.idx >= 0 {
			if err := tx.Model(&models.Block{}).Where("id = ?", existing[p.idx].ID).Updates(fields).Error; err != nil {
				return err
			}
			continue
		}
		nb := models.Block{ID: uuid.NewString(), GreetingID: g.ID, SectionIndex: p.sec, SectionTitle: p.title, Position: p.pos,
			Kind: p.b.Kind, Text: p.b.Text, PauseMs: p.b.PauseMs, Provider: p.b.Provider, Voice: p.b.Voice, Speed: p.b.Speed, Style: p.b.Style}
		if err := tx.Create(&nb).Error; err != nil {
			return err
		}
	}
	fields := map[string]any{"script": src, "updated_at": time.Now(), "updated_by": userID}
	if bump {
		fields["version"] = gorm.Expr("version + 1")
	}
	if err := tx.Model(&models.Greeting{}).Where("id = ?", g.ID).Updates(fields).Error; err != nil {
		return err
	}
	g.Script, g.UpdatedBy = src, &userID
	if bump {
		g.Version++
	}
	return nil
}

// BlockEdit changes one block from the blocks view or the timeline; the
// script is rewritten to match.
type BlockEdit struct {
	Text       *string  `json:"text"`
	PauseMs    *int     `json:"pause_ms"`
	Provider   *string  `json:"provider"`
	Voice      *string  `json:"voice"`
	Speed      *float64 `json:"speed"` // 0 clears
	Style      *string  `json:"style"`
	Delete     bool     `json:"delete"`
	InsertKind string   `json:"insert_kind"` // "pause" or "speech": insert a new block after this one
	InsertText string   `json:"insert_text"`

	// Timeline edits.
	TrimStartMs *int    `json:"trim_start_ms"` // cut this much from the start of the audio
	TrimEndMs   *int    `json:"trim_end_ms"`   // and this much from the end
	Duplicate   bool    `json:"duplicate"`     // put a copy, recording included, right after it
	Move        *Anchor `json:"move"`          // move it to the anchor
	SplitAtMs   *int    `json:"split_at_ms"`   // clips only: split in two this far into what plays
}

func (s *Store) EditBlock(ctx context.Context, blockID string, e BlockEdit, userID string) (string, error) {
	var greetingID string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target models.Block
		if err := tx.First(&target, "id = ?", blockID).Error; err != nil {
			return notFound(err, "block")
		}
		greetingID = target.GreetingID
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return err
		}
		secs, err := loadSections(tx, &g)
		if err != nil {
			return err
		}
		si, bi, ok := find(secs, blockID)
		if !ok {
			return fmt.Errorf("%w: block not found", ErrNotFound)
		}
		b := secs[si].Blocks[bi]
		var copied *models.Block // a new block that takes a copy of b's recording
		// How the history describes it. Changes to the words fold into other
		// saves; what is done to the timeline gets an entry of its own.
		kind, note, name := models.RevEdit, "", blockName(b)

		if e.Text != nil {
			b.Text = strings.TrimSpace(*e.Text)
			if b.Kind == script.KindClip {
				b.Text = script.ClipName(b.Text)
			}
		}
		if e.PauseMs != nil {
			b.PauseMs = min(max(*e.PauseMs, 0), script.MaxPauseMs)
		}
		if e.Provider != nil {
			b.Provider = strings.TrimSpace(*e.Provider)
		}
		if e.Voice != nil {
			b.Voice = strings.TrimSpace(*e.Voice)
		}
		if e.Style != nil {
			b.Style = strings.TrimSpace(*e.Style)
		}
		if e.Speed != nil {
			if *e.Speed <= 0 {
				b.Speed = nil
			} else {
				v := *e.Speed
				b.Speed = &v
			}
		}
		if e.TrimStartMs != nil || e.TrimEndMs != nil {
			if b.Kind == script.KindPause {
				return fmt.Errorf("%w: set a pause's length instead of cutting it", ErrInvalid)
			}
			if e.TrimStartMs != nil {
				b.TrimStartMs = max(0, *e.TrimStartMs)
			}
			if e.TrimEndMs != nil {
				b.TrimEndMs = max(0, *e.TrimEndMs)
			}
			kind, note = models.RevTimeline, "Cut "+name
			if b.TrimStartMs+b.TrimEndMs == 0 {
				note = "Undid the cuts in " + name
			}
		}

		switch {
		case e.Delete:
			kind, note = models.RevTimeline, "Removed "+name
			secs[si].Blocks = append(secs[si].Blocks[:bi], secs[si].Blocks[bi+1:]...)
		case e.InsertKind == script.KindPause:
			insertAt(&secs[si], bi+1, &models.Block{Kind: script.KindPause, PauseMs: script.DefaultPauseMs})
		case e.InsertKind == script.KindSpeech:
			text := strings.TrimSpace(e.InsertText)
			if text == "" {
				text = "New line."
			}
			insertAt(&secs[si], bi+1, &models.Block{Kind: script.KindSpeech, Text: text})
		case e.Duplicate:
			kind, note = models.RevTimeline, "Duplicated "+name
			c := *b
			c.ID, c.CurrentTakeID, c.CreatedAt = "", nil, time.Time{}
			insertAt(&secs[si], bi+1, &c)
			copied = &c
		case e.Move != nil:
			if e.Move.BlockID == blockID {
				break
			}
			kind, note = models.RevTimeline, "Moved "+name
			secs[si].Blocks = append(secs[si].Blocks[:bi], secs[si].Blocks[bi+1:]...)
			place(&secs, b, *e.Move)
		case e.SplitAtMs != nil:
			if b.Kind != script.KindClip {
				return fmt.Errorf("%w: only audio clips can be split; split speech with [break] in the script", ErrInvalid)
			}
			files, err := s.clipFiles(tx, g.ID)
			if err != nil {
				return err
			}
			f, ok := files[b.Text]
			if !ok {
				return fmt.Errorf("%w: there is no kept audio named %q", ErrInvalid, b.Text)
			}
			plays := cutLength(f.DurationMs, *b)
			at := *e.SplitAtMs
			if at < audio.MinCutMs || at > plays-audio.MinCutMs {
				return fmt.Errorf("%w: split somewhere inside the clip", ErrInvalid)
			}
			kind, note = models.RevTimeline, "Split "+name+" in two"
			second := *b
			second.ID, second.CreatedAt = "", time.Time{}
			second.TrimStartMs = b.TrimStartMs + at
			b.TrimEndMs = max(0, f.DurationMs-b.TrimStartMs-at)
			insertAt(&secs[si], bi+1, &second)
		}

		if _, err := s.writeSections(tx, &g, secs, userID); err != nil {
			return err
		}
		if copied != nil {
			if err := copyCurrentTake(tx, &target, copied); err != nil {
				return err
			}
		}
		return s.record(tx, &g, kind, note, nil, userID)
	})
	return greetingID, err
}

// ---- Takes ------------------------------------------------------------------------------

// Enqueue queues generation for blocks of a greeting. blockIDs nil = every speech block.
// onlyNeeded skips blocks that are already ready.
func (s *Store) Enqueue(ctx context.Context, greetingID string, blockIDs []string, onlyNeeded bool, userID string) (int, error) {
	v, err := s.GreetingView(ctx, greetingID)
	if err != nil {
		return 0, err
	}
	want := map[string]bool{}
	for _, id := range blockIDs {
		want[id] = true
	}
	ctx2 := readingContext(v.Sections)
	var takes []models.Take
	for _, sec := range v.Sections {
		for _, b := range sec.Blocks {
			if b.Kind != script.KindSpeech || (blockIDs != nil && !want[b.ID]) {
				continue
			}
			if b.State == StateGenerating || (onlyNeeded && b.State == StateReady) {
				continue
			}
			if strings.TrimSpace(b.Spec.Text) == "" {
				continue
			}
			if b.Problem != "" {
				return 0, fmt.Errorf("%w: %s", ErrInvalid, strings.TrimSuffix(b.Problem, "."))
			}
			takes = append(takes, models.Take{
				ID: uuid.NewString(), BlockID: b.ID, Status: models.TakePending, CreatedBy: &userID,
				Provider: b.Spec.Provider, Voice: b.Spec.Voice, Text: b.Spec.Text, Speed: b.Spec.Speed,
				Model: b.Spec.Model, Instructions: b.Spec.Instructions, SpecHash: b.Spec.Hash(),
				PrevText: ctx2[b.ID].prev, NextText: ctx2[b.ID].next,
			})
		}
	}
	if len(takes) == 0 {
		return 0, nil
	}
	return len(takes), s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		if err := tx.Create(&takes).Error; err != nil {
			return err
		}
		// Leave a checkpoint of the script as it was sent for recording.
		texts := make([]string, len(takes))
		for i, t := range takes {
			texts[i] = t.Text
		}
		return s.record(tx, &g, models.RevGenerate, s.voiceNote(tx, takes), texts, userID)
	})
}

// contextChars caps how much neighbouring script is sent with a block.
const contextChars = 500

type around struct{ prev, next string }

// readingContext gives each speech block the script read just before and after
// it by the same voice, across pauses, clips and sections, so a block recorded
// on its own still sounds like part of one continuous reading.
func readingContext(secs []SectionView) map[string]around {
	var speech []BlockView
	for _, sec := range secs {
		for _, b := range sec.Blocks {
			if b.Kind == script.KindSpeech && strings.TrimSpace(b.Spec.Text) != "" {
				speech = append(speech, b)
			}
		}
	}
	same := func(a, b BlockView) bool { return a.Spec.Provider == b.Spec.Provider && a.Spec.Voice == b.Spec.Voice }
	out := make(map[string]around, len(speech))
	for i, b := range speech {
		var prev, next []string
		n := 0
		for j := i - 1; j >= 0 && same(speech[j], b) && n < contextChars; j-- {
			t := strings.TrimSpace(speech[j].Spec.Text)
			prev = append([]string{t}, prev...)
			n += len(t)
		}
		n = 0
		for j := i + 1; j < len(speech) && same(speech[j], b) && n < contextChars; j++ {
			t := strings.TrimSpace(speech[j].Spec.Text)
			next = append(next, t)
			n += len(t)
		}
		out[b.ID] = around{prev: tailChars(strings.Join(prev, " "), contextChars), next: headChars(strings.Join(next, " "), contextChars)}
	}
	return out
}

// tailChars keeps the last n bytes of s, starting on a word.
func tailChars(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// headChars keeps the first n bytes of s, ending on a word.
func headChars(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	return s
}

// voiceNote names the voices a batch of takes used: "ElevenLabs · Rachel".
func (s *Store) voiceNote(tx *gorm.DB, takes []models.Take) string {
	var provs []models.Provider
	tx.Select("id", "label").Find(&provs)
	label := map[string]string{}
	for _, p := range provs {
		label[p.ID] = p.Label
	}
	var parts []string
	seen := map[string]bool{}
	for _, t := range takes {
		name := label[t.Provider]
		if name == "" {
			name = t.Provider
		}
		if t.Voice != "" {
			name += " · " + t.Voice
		}
		if !seen[name] {
			seen[name] = true
			parts = append(parts, name)
		}
	}
	return strings.Join(parts, ", ")
}

func (s *Store) BlockGreetingID(ctx context.Context, blockID string) (string, error) {
	var b models.Block
	err := s.db.WithContext(ctx).Select("greeting_id").First(&b, "id = ?", blockID).Error
	return b.GreetingID, notFound(err, "block")
}

func (s *Store) SetCurrentTake(ctx context.Context, blockID, takeID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return syncBlockTimeline(tx, blockID, func() error {
			res := tx.Exec(`UPDATE blocks SET current_take_id = ?, trim_start_ms = 0, trim_end_ms = 0 WHERE id = ? AND deleted_at IS NULL
				AND EXISTS (SELECT 1 FROM takes WHERE id = ? AND block_id = ? AND status = 'ready')`, takeID, blockID, takeID, blockID)
			if res.Error == nil && res.RowsAffected == 0 {
				return fmt.Errorf("%w: take is not a finished recording of this block", ErrInvalid)
			}
			return res.Error
		})
	})
}

func (s *Store) DeleteTake(ctx context.Context, takeID string) error {
	return s.db.WithContext(ctx).Delete(&models.Take{}, "id = ? AND status IN ('ready','failed')", takeID).Error
}

// AddUploadedTake stores an uploaded recording as a ready take and makes it current.
func (s *Store) AddUploadedTake(ctx context.Context, blockID, filename string, pcm []byte, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var b models.Block
		if err := tx.First(&b, "id = ?", blockID).Error; err != nil {
			return notFound(err, "block")
		}
		return syncBlockTimeline(tx, blockID, func() error { return addUpload(tx, &b, filename, pcm, userID) })
	})
}

func addUpload(tx *gorm.DB, b *models.Block, filename string, pcm []byte, userID string) error {
	now := time.Now()
	t := models.Take{ID: uuid.NewString(), BlockID: b.ID, Status: models.TakeReady, Provider: "upload", CreatedBy: &userID,
		Voice: filename, Text: b.Text, Speed: 1, SpecHash: "upload", DurationMs: audio.DurationMs(pcm),
		TrimmedMs: audio.DurationMs(audio.Trim(pcm)), FinishedAt: &now}
	if err := tx.Create(&t).Error; err != nil {
		return err
	}
	if err := tx.Create(&models.TakeAudio{TakeID: t.ID, PCM: pcm}).Error; err != nil {
		return err
	}
	return tx.Model(b).Updates(map[string]any{"current_take_id": t.ID, "trim_start_ms": 0, "trim_end_ms": 0}).Error
}

func (s *Store) TakePCM(ctx context.Context, takeID string) ([]byte, error) {
	var a models.TakeAudio
	err := s.db.WithContext(ctx).First(&a, "take_id = ?", takeID).Error
	return a.PCM, notFound(err, "recording")
}

// ---- Worker queue -----------------------------------------------------------------------

func (s *Store) ResetStuckTakes(ctx context.Context) error {
	return s.db.WithContext(ctx).Model(&models.Take{}).Where("status = ?", models.TakeProcessing).Update("status", models.TakePending).Error
}

// ClaimTake atomically moves the oldest pending take to processing. Returns nil when idle.
func (s *Store) ClaimTake(ctx context.Context) (*models.Take, error) {
	var t models.Take
	res := s.db.WithContext(ctx).Raw(`UPDATE takes SET status = 'processing'
		WHERE id = (SELECT id FROM takes WHERE status = 'pending' ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1)
		RETURNING *`).Scan(&t)
	if res.Error != nil || res.RowsAffected == 0 {
		return nil, res.Error
	}
	return &t, nil
}

func (s *Store) CompleteTake(ctx context.Context, t *models.Take, pcm []byte) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return syncBlockTimeline(tx, t.BlockID, func() error { return completeTake(tx, t, pcm) })
	})
}

func completeTake(tx *gorm.DB, t *models.Take, pcm []byte) error {
	if err := tx.Create(&models.TakeAudio{TakeID: t.ID, PCM: pcm}).Error; err != nil {
		return err
	}
	now := time.Now()
	if err := tx.Model(&models.Take{}).Where("id = ?", t.ID).Updates(map[string]any{
		"status": models.TakeReady, "duration_ms": audio.DurationMs(pcm), "trimmed_ms": audio.DurationMs(audio.Trim(pcm)), "finished_at": now, "error": "",
	}).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.Block{}).Where("id = ?", t.BlockID).Updates(map[string]any{"current_take_id": t.ID, "trim_start_ms": 0, "trim_end_ms": 0}).Error; err != nil {
		return err
	}
	return tx.Exec(`UPDATE greetings SET updated_at = now() WHERE id = (SELECT greeting_id FROM blocks WHERE id = ?)`, t.BlockID).Error
}

func (s *Store) FailTake(ctx context.Context, id string, cause error) error {
	return s.db.WithContext(ctx).Model(&models.Take{}).Where("id = ?", id).Updates(map[string]any{
		"status": models.TakeFailed, "error": cause.Error(), "finished_at": time.Now(),
	}).Error
}

// ---- Assembly ----------------------------------------------------------------------------

type MissingError struct{ Blocks []string }

func (e *MissingError) Error() string {
	return fmt.Sprintf("%d block(s) have no audio yet", len(e.Blocks))
}

// Assemble returns the full greeting (or one section when section >= 0) as PCM.
func (s *Store) Assemble(ctx context.Context, greetingID string, section int) ([]byte, models.Settings, error) {
	g, err := s.getGreeting(ctx, greetingID)
	if err != nil {
		return nil, models.Settings{}, err
	}
	st := g.Settings.V
	layers, err := s.layers(s.db.WithContext(ctx), greetingID)
	if err != nil {
		return nil, st, err
	}
	var blocks []models.Block
	q := s.db.WithContext(ctx).Where("greeting_id = ?", greetingID).Order("section_index, position")
	// A section with nothing under the voice is just its own blocks; with
	// tracks under it, it is its stretch of the full mix.
	alone := section >= 0 && len(layers) == 0
	if alone {
		q = q.Where("section_index = ?", section)
	}
	if err := q.Find(&blocks).Error; err != nil {
		return nil, st, err
	}
	pcm, missing, err := s.blockAudio(ctx, greetingID, blocks)
	if err != nil {
		return nil, st, err
	}
	if len(missing) > 0 {
		return nil, st, &MissingError{missing}
	}
	pieces := make([]audio.Piece, len(blocks))
	for i, b := range blocks {
		pieces[i] = piece(b, pcm[b.ID])
	}
	voice := audio.Assemble(pieces, st.GapMs, st.TrimSilence)
	if alone {
		return voice, st, nil
	}
	spans := audio.Layout(pieces, st.GapMs, st.TrimSilence)
	splits, err := s.splits(s.db.WithContext(ctx), greetingID)
	if err != nil {
		return nil, st, err
	}
	placed, _, _, err := s.placeLayers(ctx, g, layers, splits, blocks, spans)
	if err != nil {
		return nil, st, err
	}
	out := mixGreeting(st, voice, placed)
	if section < 0 {
		return out, st, nil
	}
	start, end := -1, 0
	for _, sp := range spans {
		if sp.Piece >= 0 && blocks[sp.Piece].SectionIndex == section {
			if start < 0 {
				start = sp.StartMs
			}
			end = sp.StartMs + sp.DurMs
		}
	}
	if start < 0 {
		return nil, st, fmt.Errorf("%w: no section %d", ErrNotFound, section+1)
	}
	lead := max(0, st.LeadInMs)
	return audio.Slice(out, lead+start, lead+end, 15), st, nil
}

// GreetingName is used for download filenames.
func (s *Store) GreetingName(ctx context.Context, id string) string {
	var g models.Greeting
	s.db.WithContext(ctx).Select("name").First(&g, "id = ?", id)
	return g.Name
}
