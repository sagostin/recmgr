// Package models holds the GORM models. The schema is created with AutoMigrate.
package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// JSONB stores any JSON-serialisable value in a Postgres jsonb column.
type JSONB[T any] struct{ V T }

func (j JSONB[T]) Value() (driver.Value, error) {
	b, err := json.Marshal(j.V)
	return string(b), err
}

func (j *JSONB[T]) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(v, &j.V)
	case string:
		return json.Unmarshal([]byte(v), &j.V)
	}
	return errors.New("jsonb: unsupported source type")
}

func (j JSONB[T]) MarshalJSON() ([]byte, error)  { return json.Marshal(j.V) }
func (j *JSONB[T]) UnmarshalJSON(b []byte) error { return json.Unmarshal(b, &j.V) }
func (JSONB[T]) GormDataType() string            { return "jsonb" }

// Profile is everything we know about a customer; it feeds the AI script suggestions.
type Profile struct {
	Industry      string `json:"industry"`
	Phone         string `json:"phone"`
	Email         string `json:"email"`
	Website       string `json:"website"`
	Address       string `json:"address"`
	Timezone      string `json:"timezone"`
	BusinessHours string `json:"business_hours"`
	Departments   string `json:"departments"` // free text, one per line: "Sales - press 1"
	Tone          string `json:"tone"`
	Language      string `json:"language"`
	Notes         string `json:"notes"`
}

type Customer struct {
	ID        string         `gorm:"type:uuid;primaryKey" json:"id"`
	Name      string         `gorm:"not null" json:"name"`
	Reference string         `gorm:"not null;default:''" json:"reference"`
	CreatedBy *string        `gorm:"type:uuid" json:"created_by"`
	Profile   JSONB[Profile] `gorm:"not null;default:'{}'" json:"profile"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	Greetings []Greeting     `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	Projects  []Project      `gorm:"constraint:OnDelete:SET NULL" json:"-"`

	Pronunciations []Pronunciation `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

// WritingRule is an instruction the AI writer follows so a voice reads the script
// well (how to write websites, street names, numbers…). With no providers it
// applies to every voice; otherwise only to drafts for those TTS providers.
type WritingRule struct {
	ID          string          `gorm:"type:uuid;primaryKey" json:"id"`
	Instruction string          `gorm:"not null" json:"instruction"`
	Providers   JSONB[[]string] `gorm:"not null;default:'[]'" json:"providers"`
	Enabled     bool            `gorm:"not null;default:true" json:"enabled"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Pronunciation rewrites a word or phrase in the text sent to a voice, for
// example "Nguyen" to "win". It belongs to at most one of a customer, a project
// or a greeting; with none it is shared by every greeting. For the same word the
// narrowest entry wins: greeting, then project, then customer, then shared.
type Pronunciation struct {
	ID         string    `gorm:"type:uuid;primaryKey" json:"id"`
	CustomerID *string   `gorm:"type:uuid;index" json:"customer_id"`
	ProjectID  *string   `gorm:"type:uuid;index" json:"project_id"`
	GreetingID *string   `gorm:"type:uuid;index" json:"greeting_id"`
	Word       string    `gorm:"not null" json:"word"`
	SayAs      string    `gorm:"not null" json:"say_as"`
	MatchCase  bool      `gorm:"not null;default:false" json:"match_case"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Project groups a customer's greetings (e.g. "Main line 2026", "Holiday
// season"). A greeting belongs to at most one project, always of its customer.
type Project struct {
	ID          string  `gorm:"type:uuid;primaryKey" json:"id"`
	CustomerID  *string `gorm:"type:uuid;index" json:"customer_id"`
	Name        string  `gorm:"not null" json:"name"`
	Description string  `gorm:"not null;default:''" json:"description"`
	// SourceProjectID is the project this one was cloned from, if any.
	SourceProjectID *string    `gorm:"type:uuid" json:"source_project_id"`
	CreatedBy       *string    `gorm:"type:uuid" json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Greetings       []Greeting `gorm:"constraint:OnDelete:SET NULL" json:"-"`

	Pronunciations []Pronunciation `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

const (
	KindTTS = "tts"
	KindLLM = "llm"
)

// Provider is a configured AI endpoint (TTS or LLM). Managed from the UI.
type Provider struct {
	ID        string                   `gorm:"primaryKey" json:"id"` // slug
	Label     string                   `gorm:"not null" json:"label"`
	Kind      string                   `gorm:"not null;check:kind IN ('tts','llm')" json:"kind"`
	Type      string                   `gorm:"not null" json:"type"` // adapter name
	BaseURL   string                   `gorm:"not null;default:''" json:"base_url"`
	APIKey    string                   `gorm:"not null;default:''" json:"-"`
	Model     string                   `gorm:"not null;default:''" json:"model"`
	Options   JSONB[map[string]string] `gorm:"not null;default:'{}'" json:"options"`
	Enabled   bool                     `gorm:"not null;default:true" json:"enabled"`
	CreatedAt time.Time                `json:"created_at"`
	UpdatedAt time.Time                `json:"updated_at"`
}

type Settings struct {
	Speed        float64 `json:"speed"`
	Model        string  `json:"model"`
	Instructions string  `json:"instructions"`
	GapMs        int     `json:"gap_ms"`
	TrimSilence  bool    `json:"trim_silence"`
	Normalize    bool    `json:"normalize"`
	LeadInMs     int     `json:"lead_in_ms"` // silence before the first block, so tracks under the voice can play alone
	TailMs       int     `json:"tail_ms"`    // and after the last
}

func DefaultSettings() Settings {
	return Settings{Speed: 1, GapMs: 300, TrimSilence: true, Normalize: true}
}

type Greeting struct {
	ID         string                   `gorm:"type:uuid;primaryKey" json:"id"`
	CustomerID *string                  `gorm:"type:uuid;index" json:"customer_id"`
	ProjectID  *string                  `gorm:"type:uuid;index" json:"project_id"`
	Name       string                   `gorm:"not null" json:"name"`
	Tags       JSONB[[]string]          `gorm:"not null;default:'[]'" json:"tags"`
	Script     string                   `gorm:"not null;default:''" json:"script"`
	Provider   string                   `gorm:"not null;default:''" json:"provider"`
	Voice      string                   `gorm:"not null;default:''" json:"voice"`
	Settings   JSONB[Settings]          `gorm:"not null;default:'{}'" json:"settings"`
	Variables  JSONB[map[string]string] `gorm:"not null;default:'{}'" json:"variables"`
	// SourceGreetingID is the greeting this one was copied from, if any.
	SourceGreetingID *string `gorm:"type:uuid" json:"source_greeting_id"`
	// Version counts script revisions; saves must name the version they edited.
	Version   int        `gorm:"not null;default:1" json:"version"`
	CreatedBy *string    `gorm:"type:uuid" json:"created_by"`
	UpdatedBy *string    `gorm:"type:uuid" json:"updated_by"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	Blocks    []Block    `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Revisions []Revision `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Files     []File     `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Splits    []Split    `gorm:"constraint:OnDelete:CASCADE" json:"-"`

	Pronunciations []Pronunciation `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

// File is audio kept with a greeting as-is: an imported render from another
// studio, a reference recording, anything not tied to one block.
type File struct {
	ID         string    `gorm:"type:uuid;primaryKey" json:"id"`
	GreetingID string    `gorm:"type:uuid;not null;index" json:"greeting_id"`
	Name       string    `gorm:"not null" json:"name"`
	Source     string    `gorm:"not null;default:''" json:"source"` // "ElevenLabs Studio", "Murf", "upload"
	Mime       string    `gorm:"not null;default:'application/octet-stream'" json:"mime"`
	Size       int       `gorm:"not null;default:0" json:"size"`
	DurationMs int       `gorm:"not null;default:0" json:"duration_ms"`
	Data       []byte    `gorm:"not null" json:"-"`
	CreatedBy  *string   `gorm:"type:uuid" json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	// CreatedByName is filled in for API responses; not a column.
	CreatedByName string `gorm:"-" json:"created_by_name"`
	// AssetID is the library audio this file was copied from, if any.
	AssetID *string       `gorm:"type:uuid;index" json:"asset_id"`
	Asset   *LibraryAsset `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	// Uses counts where the greeting plays this file; filled in for API responses.
	Uses FileUses `gorm:"-" json:"uses"`
}

// FileUses counts the places a kept file plays in its greeting.
type FileUses struct {
	Clips  int `json:"clips"`  // clip blocks in the script
	Layers int `json:"layers"` // tracks under the voice
}

const (
	RevCreated  = "created"
	RevEdit     = "edit"
	RevTimeline = "timeline" // an edit made to the timeline: a block moved, a cut, a track, a split
	RevGenerate = "generate"
	RevRestore  = "restore"
	RevBaseline = "baseline" // history began after the greeting already existed
)

// Revision is a saved snapshot of a greeting: its script plus everything that
// shapes the audio. Back-to-back saves by one person fold into one revision, and
// every generation leaves a checkpoint, so the history reads as "what changed, when".
type Revision struct {
	ID         string                   `gorm:"type:uuid;primaryKey" json:"id"`
	GreetingID string                   `gorm:"type:uuid;not null;uniqueIndex:revisions_number_idx,priority:1" json:"greeting_id"`
	Number     int                      `gorm:"not null;uniqueIndex:revisions_number_idx,priority:2" json:"number"`
	Kind       string                   `gorm:"not null" json:"kind"`
	Note       string                   `gorm:"not null;default:''" json:"note"`
	Label      string                   `gorm:"not null;default:''" json:"label"` // a name someone gave this version
	Name       string                   `gorm:"not null;default:''" json:"name"`
	Script     string                   `gorm:"not null;default:''" json:"script"`
	Provider   string                   `gorm:"not null;default:''" json:"provider"`
	Voice      string                   `gorm:"not null;default:''" json:"voice"`
	Settings   JSONB[Settings]          `gorm:"not null;default:'{}'" json:"settings"`
	Variables  JSONB[map[string]string] `gorm:"not null;default:'{}'" json:"variables"`
	Tags       JSONB[[]string]          `gorm:"not null;default:'[]'" json:"tags"`
	Added      int                      `gorm:"not null;default:0" json:"added"`        // script lines vs the revision before
	Removed    int                      `gorm:"not null;default:0" json:"removed"`      //
	Saves      int                      `gorm:"not null;default:1" json:"saves"`        // saves folded into this revision
	Takes      int                      `gorm:"not null;default:0" json:"takes"`        // generate: recordings queued
	Generated  JSONB[[]string]          `gorm:"not null;default:'[]'" json:"generated"` // generate: the blocks' text
	// Timeline is what the script doesn't hold. The latest revision's follows the
	// greeting as recordings finish; nil for revisions made before it was kept.
	Timeline  JSONB[*TimelineState] `gorm:"not null;default:'null'" json:"timeline"`
	CreatedBy *string               `gorm:"type:uuid" json:"created_by"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
	// CreatedByName is filled in for API responses; not a column.
	CreatedByName string `gorm:"-" json:"created_by_name"`
}

// TimelineState is the timeline as a revision saw it. Blocks are in script
// order, one for each block the revision's script parses to.
type TimelineState struct {
	Blocks []BlockState `json:"blocks"`
	Layers []LayerState `json:"layers"`
	Splits []Split      `json:"splits"`
}

// BlockState is which block stood in a place, its recording and its cuts.
type BlockState struct {
	ID          string  `json:"id"`
	TakeID      *string `json:"take_id,omitempty"`
	TrimStartMs int     `json:"trim_start_ms,omitempty"`
	TrimEndMs   int     `json:"trim_end_ms,omitempty"`
}

// LayerState is a track and the name its file had.
type LayerState struct {
	Layer
	Name string `json:"name"`
}

// Block is one piece of a greeting. Blocks taken out of the script are only
// marked deleted, so their recordings are there when a revision is brought back.
type Block struct {
	ID            string         `gorm:"type:uuid;primaryKey" json:"id"`
	GreetingID    string         `gorm:"type:uuid;not null;index:blocks_order_idx,priority:1" json:"greeting_id"`
	SectionIndex  int            `gorm:"not null;index:blocks_order_idx,priority:2" json:"section_index"`
	SectionTitle  string         `gorm:"not null;default:''" json:"section_title"`
	Position      int            `gorm:"not null;index:blocks_order_idx,priority:3" json:"position"`
	Kind          string         `gorm:"not null" json:"kind"` // speech | pause | clip (checked in code)
	Text          string         `gorm:"not null;default:''" json:"text"`
	PauseMs       int            `gorm:"not null;default:0" json:"pause_ms"`
	Provider      string         `gorm:"not null;default:''" json:"provider"`
	Voice         string         `gorm:"not null;default:''" json:"voice"`
	Speed         *float64       `json:"speed"`
	Style         string         `gorm:"not null;default:''" json:"style"`
	CurrentTakeID *string        `gorm:"type:uuid" json:"current_take_id"`
	TrimStartMs   int            `gorm:"not null;default:0" json:"trim_start_ms"` // cut from the start on the timeline; not in the script
	TrimEndMs     int            `gorm:"not null;default:0" json:"trim_end_ms"`   // cut from the end; a new recording starts uncut
	CreatedAt     time.Time      `json:"created_at"`
	Takes         []Take         `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	DeletedAt     gorm.DeletedAt `gorm:"index" json:"-"`
}

const (
	TakePending    = "pending"
	TakeProcessing = "processing"
	TakeReady      = "ready"
	TakeFailed     = "failed"
)

type Take struct {
	ID           string  `gorm:"type:uuid;primaryKey" json:"id"`
	BlockID      string  `gorm:"type:uuid;not null;index:takes_block_idx,priority:1" json:"block_id"`
	Status       string  `gorm:"not null;default:'pending';check:status IN ('pending','processing','ready','failed');index:takes_pending_idx,where:status = 'pending'" json:"status"`
	Provider     string  `gorm:"not null" json:"provider"`
	Voice        string  `gorm:"not null;default:''" json:"voice"`
	Text         string  `gorm:"not null" json:"text"`
	Speed        float64 `gorm:"not null;default:1" json:"speed"`
	Model        string  `gorm:"not null;default:''" json:"model"`
	Instructions string  `gorm:"not null;default:''" json:"instructions"`
	// PrevText and NextText are the script around this block when it was queued,
	// sent as context so a block reads as part of one continuous delivery.
	PrevText   string     `gorm:"not null;default:''" json:"-"`
	NextText   string     `gorm:"not null;default:''" json:"-"`
	SpecHash   string     `gorm:"not null" json:"-"`
	DurationMs int        `gorm:"not null;default:0" json:"duration_ms"`
	TrimmedMs  int        `gorm:"not null;default:0" json:"trimmed_ms"` // length with the silence around it trimmed, as exported
	Error      string     `gorm:"not null;default:''" json:"error"`
	CreatedAt  time.Time  `gorm:"index:takes_block_idx,priority:2,sort:desc" json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	CreatedBy  *string    `gorm:"type:uuid" json:"created_by"`
	// CreatedByName is filled in for API responses; not a column.
	CreatedByName string     `gorm:"-" json:"created_by_name"`
	Audio         *TakeAudio `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

// Layer is a kept audio file on a track under the greeting's voice: music,
// ambience, a sound. It can loop, fade, and duck while the voice (and,
// optionally, the tracks above it) play. Not part of the script.
type Layer struct {
	ID         string    `gorm:"type:uuid;primaryKey" json:"id"`
	GreetingID string    `gorm:"type:uuid;not null;index" json:"greeting_id"`
	Greeting   *Greeting `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	FileID     string    `gorm:"type:uuid;not null;index" json:"file_id"`
	File       *File     `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Track      int       `gorm:"not null;default:0" json:"track"` // 0 is the track right under the voice
	// Where it starts: OffsetMs from the start of AnchorBlockID, or from the
	// very start of the greeting when there is no anchor.
	AnchorBlockID *string   `gorm:"type:uuid" json:"anchor_block_id"`
	AnchorBlock   *Block    `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	OffsetMs      int       `gorm:"not null;default:0" json:"offset_ms"`
	TrimStartMs   int       `gorm:"not null;default:0" json:"trim_start_ms"` // skip this much of the file
	LengthMs      int       `gorm:"not null;default:0" json:"length_ms"`     // 0: the file once, or to the end of the greeting when looping
	Loop          bool      `gorm:"not null;default:false" json:"loop"`
	VolumeDb      float64   `gorm:"not null;default:-12" json:"volume_db"`
	FadeInMs      int       `gorm:"not null;default:300" json:"fade_in_ms"`
	FadeOutMs     int       `gorm:"not null;default:1000" json:"fade_out_ms"`
	Duck          bool      `gorm:"not null;default:true" json:"duck"`
	DuckDb        float64   `gorm:"not null;default:12" json:"duck_db"` // how far it dips under the voice
	AttackMs      int       `gorm:"not null;default:150" json:"attack_ms"`
	ReleaseMs     int       `gorm:"not null;default:500" json:"release_ms"`
	DuckUnder     bool      `gorm:"not null;default:false" json:"duck_under_tracks"` // also dip under the tracks above
	Muted         bool      `gorm:"not null;default:false" json:"muted"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// Split is a point where the greeting is cut into separate files, across the
// voice and every track. It is pinned to a block, so it keeps its place when
// the audio before it changes length.
type Split struct {
	ID            string  `gorm:"type:uuid;primaryKey" json:"id"`
	GreetingID    string  `gorm:"type:uuid;not null;index" json:"greeting_id"`
	AnchorBlockID *string `gorm:"type:uuid" json:"anchor_block_id"`
	AnchorBlock   *Block  `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	// OffsetMs is from the block's start, or from its end when FromEnd is set.
	OffsetMs  int       `gorm:"not null;default:0" json:"offset_ms"`
	FromEnd   bool      `gorm:"not null;default:false" json:"from_end"`
	CreatedAt time.Time `json:"created_at"`
}

// FileAudio is a kept file decoded to internal PCM, made the first time the
// file is used as a clip in a greeting.
type FileAudio struct {
	FileID string `gorm:"type:uuid;primaryKey"`
	File   *File  `gorm:"constraint:OnDelete:CASCADE"`
	PCM    []byte `gorm:"not null"`
}

func (FileAudio) TableName() string { return "file_audio" }

// TakeAudio holds mono s16le PCM at 24 kHz. Kept in its own table so take
// listings stay light, and in Postgres so one volume holds everything.
type TakeAudio struct {
	TakeID string `gorm:"type:uuid;primaryKey"`
	PCM    []byte `gorm:"not null"`
}

func (TakeAudio) TableName() string { return "take_audio" }

const (
	RoleViewer = "viewer"
	RoleEditor = "editor"
	RoleAdmin  = "admin"
)

// RoleRank orders roles so a route can require "at least editor".
func RoleRank(role string) int {
	switch role {
	case RoleAdmin:
		return 3
	case RoleEditor:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

type User struct {
	ID           string     `gorm:"type:uuid;primaryKey" json:"id"`
	Email        string     `gorm:"not null;uniqueIndex" json:"email"` // stored lower-case
	Name         string     `gorm:"not null" json:"name"`
	Role         string     `gorm:"not null;default:'editor';check:role IN ('admin','editor','viewer')" json:"role"`
	PasswordHash string     `gorm:"not null" json:"-"`
	Disabled     bool       `gorm:"not null;default:false" json:"disabled"`
	LastLoginAt  *time.Time `json:"last_login_at"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// Session is a login. Only a hash of the cookie token is stored.
type Session struct {
	TokenHash string    `gorm:"primaryKey"`
	UserID    string    `gorm:"type:uuid;not null;index"`
	User      User      `gorm:"constraint:OnDelete:CASCADE"`
	UserAgent string    `gorm:"not null;default:''"`
	ExpiresAt time.Time `gorm:"not null;index"`
	CreatedAt time.Time
}

// ---- Sharing with customers --------------------------------------------------------

const (
	ShareGreetings = "greetings" // the greetings listed in GreetingIDs
	ShareProject   = "project"   // every greeting in ProjectID, as it is when opened
	ShareCustomer  = "customer"  // every greeting of the customer: the start of a customer portal
)

// ShareLink lets someone outside the team open chosen greetings without an
// account: read the script, listen, and (if allowed) ask for changes. Nothing
// shared can be edited from the link. AllowedEmails, when set, asks the visitor
// for one of those addresses first; it is a light check, not a login.
type ShareLink struct {
	ID            string          `gorm:"type:uuid;primaryKey" json:"id"`
	Token         string          `gorm:"not null;uniqueIndex" json:"token"`
	CustomerID    *string         `gorm:"type:uuid;index" json:"customer_id"`
	Customer      *Customer       `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Scope         string          `gorm:"not null;check:scope IN ('greetings','project','customer')" json:"scope"`
	ProjectID     *string         `gorm:"type:uuid" json:"project_id"`
	Project       *Project        `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	GreetingIDs   JSONB[[]string] `gorm:"not null;default:'[]'" json:"greeting_ids"`
	Title         string          `gorm:"not null;default:''" json:"title"`
	Message       string          `gorm:"not null;default:''" json:"message"` // shown to the customer at the top
	AllowRequests bool            `gorm:"not null;default:true" json:"allow_requests"`
	AllowedEmails JSONB[[]string] `gorm:"not null;default:'[]'" json:"allowed_emails"` // lower-case; empty = anyone with the link
	ExpiresAt     *time.Time      `json:"expires_at"`
	RevokedAt     *time.Time      `json:"revoked_at"`
	Views         int             `gorm:"not null;default:0" json:"views"`
	LastViewedAt  *time.Time      `json:"last_viewed_at"`
	CreatedBy     *string         `gorm:"type:uuid" json:"created_by"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	// Filled in for API responses; not columns.
	CreatedByName string `gorm:"-" json:"created_by_name"`
	CustomerName  string `gorm:"-" json:"customer_name"`
	ProjectName   string `gorm:"-" json:"project_name"`
}

// Active reports whether the link can still be opened.
func (l *ShareLink) Active(now time.Time) bool {
	return l.RevokedAt == nil && (l.ExpiresAt == nil || now.Before(*l.ExpiresAt))
}

const (
	RequestOpen       = "open"
	RequestInProgress = "in_progress"
	RequestInReview   = "in_review" // a review link is out for the customer to approve
	RequestDone       = "done"
	RequestDeclined   = "declined"
)

// ChangeRequest is a change a customer asked for, from a share link or logged
// by the team on their behalf. The team makes the change; the request tracks it.
type ChangeRequest struct {
	ID             string                   `gorm:"type:uuid;primaryKey" json:"id"`
	Number         int                      `gorm:"not null;default:0" json:"number"` // shown as #12
	CustomerID     *string                  `gorm:"type:uuid;index" json:"customer_id"`
	Customer       *Customer                `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	ShareLinkID    *string                  `gorm:"type:uuid;index" json:"share_link_id"`
	ShareLink      *ShareLink               `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	GreetingID     *string                  `gorm:"type:uuid;index" json:"greeting_id"`
	Greeting       *Greeting                `gorm:"constraint:OnDelete:SET NULL" json:"-"`
	GreetingName   string                   `gorm:"not null;default:''" json:"greeting_name"`   // kept if the greeting is deleted
	GreetingVer    int                      `gorm:"not null;default:0" json:"greeting_version"` // script version the customer saw
	Status         string                   `gorm:"not null;default:'open';index" json:"status"`
	Source         string                   `gorm:"not null;default:'customer'" json:"source"` // customer | staff
	RequesterName  string                   `gorm:"not null;default:''" json:"requester_name"`
	RequesterEmail string                   `gorm:"not null;default:''" json:"requester_email"`
	Message        string                   `gorm:"not null" json:"message"`
	Section        string                   `gorm:"not null;default:''" json:"section"` // the part they pointed at, as they saw it
	Quote          string                   `gorm:"not null;default:''" json:"quote"`
	Variables      JSONB[map[string]string] `gorm:"not null;default:'{}'" json:"variables"` // suggested new values
	// Where the change is being made, once work starts: the greeting itself
	// (in_place), a copy of it (new_greeting) or a clone of its project.
	WorkMode         string           `gorm:"not null;default:''" json:"work_mode"`
	TargetGreetingID *string          `gorm:"type:uuid" json:"target_greeting_id"`
	TargetProjectID  *string          `gorm:"type:uuid" json:"target_project_id"`
	CreatedBy        *string          `gorm:"type:uuid" json:"created_by"`
	ResolvedBy       *string          `gorm:"type:uuid" json:"resolved_by"`
	ResolvedAt       *time.Time       `json:"resolved_at"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
	Comments         []RequestComment `gorm:"foreignKey:RequestID;constraint:OnDelete:CASCADE" json:"comments,omitempty"`
	Reviews          []Review         `gorm:"foreignKey:RequestID;constraint:OnDelete:CASCADE" json:"-"`
	Snapshots        []Snapshot       `gorm:"foreignKey:RequestID;constraint:OnDelete:CASCADE" json:"-"`
}

const (
	WorkInPlace      = "in_place"
	WorkNewGreeting  = "new_greeting"
	WorkCloneProject = "clone_project"
)

const (
	ReviewPending          = "pending"
	ReviewApproved         = "approved"
	ReviewChangesRequested = "changes_requested"
	ReviewWithdrawn        = "withdrawn"
)

// Review is a link that shows the customer what changed for a request, before
// and after, so they can approve it or ask for more changes.
type Review struct {
	ID           string     `gorm:"type:uuid;primaryKey" json:"id"`
	RequestID    string     `gorm:"type:uuid;not null;index" json:"request_id"`
	Token        string     `gorm:"not null;uniqueIndex" json:"token"`
	Message      string     `gorm:"not null;default:''" json:"message"`
	Status       string     `gorm:"not null;default:'pending'" json:"status"`
	ExpiresAt    *time.Time `json:"expires_at"`
	DecidedAt    *time.Time `json:"decided_at"`
	DecidedName  string     `gorm:"not null;default:''" json:"decided_name"`
	DecidedEmail string     `gorm:"not null;default:''" json:"decided_email"`
	DecisionNote string     `gorm:"not null;default:''" json:"decision_note"`
	Views        int        `gorm:"not null;default:0" json:"views"`
	CreatedBy    *string    `gorm:"type:uuid" json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	Snapshots    []Snapshot `gorm:"foreignKey:ReviewID;constraint:OnDelete:CASCADE" json:"-"`
}

// Snapshot freezes a greeting as the customer reads and hears it: "before" when
// work on a request starts, "after" when a review is sent. Later edits and
// deleted takes don't change what a review shows.
type Snapshot struct {
	ID         string                   `gorm:"type:uuid;primaryKey" json:"id"`
	RequestID  string                   `gorm:"type:uuid;not null;index" json:"request_id"`
	ReviewID   *string                  `gorm:"type:uuid;index" json:"review_id"`
	Side       string                   `gorm:"not null" json:"side"` // before | after
	GreetingID string                   `gorm:"type:uuid;not null" json:"greeting_id"`
	SourceID   string                   `gorm:"type:uuid;not null" json:"source_id"` // the original greeting, to pair before with after
	Name       string                   `gorm:"not null;default:''" json:"name"`
	Text       string                   `gorm:"not null;default:''" json:"text"`
	Variables  JSONB[map[string]string] `gorm:"not null;default:'{}'" json:"variables"`
	DurationMs int                      `gorm:"not null;default:0" json:"duration_ms"`
	HasAudio   bool                     `gorm:"not null;default:false" json:"has_audio"`
	CreatedAt  time.Time                `json:"created_at"`
	Audio      *SnapshotAudio           `gorm:"constraint:OnDelete:CASCADE" json:"-"`
}

type SnapshotAudio struct {
	SnapshotID string `gorm:"type:uuid;primaryKey"`
	PCM        []byte `gorm:"not null"`
}

func (SnapshotAudio) TableName() string { return "snapshot_audio" }

// RequestComment is one message on a change request. Team comments are shown
// to the customer on the share link; customer comments come from it.
type RequestComment struct {
	ID         string    `gorm:"type:uuid;primaryKey" json:"id"`
	RequestID  string    `gorm:"type:uuid;not null;index" json:"request_id"`
	Author     string    `gorm:"not null;check:author IN ('staff','customer')" json:"author"`
	AuthorName string    `gorm:"not null;default:''" json:"author_name"`
	UserID     *string   `gorm:"type:uuid" json:"user_id"`
	Body       string    `gorm:"not null" json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

func All() []any {
	return []any{&User{}, &Session{}, &Customer{}, &Pronunciation{}, &WritingRule{}, &Provider{}, &Project{}, &Greeting{}, &Block{}, &Take{}, &TakeAudio{}, &Revision{}, &File{}, &FileAudio{}, &Layer{}, &Split{},
		&ShareLink{}, &ChangeRequest{}, &RequestComment{}, &Review{}, &Snapshot{}, &SnapshotAudio{}, &VoiceSample{}, &LibraryAsset{}}
}

// VoiceSample is a short rendering of one voice, kept so auditioning voices
// costs one synthesis per voice and text. Key hashes everything that changes
// the sound; Variant hashes all of it but the voice, to list what is cached.
type VoiceSample struct {
	Key        string    `gorm:"primaryKey"`
	Variant    string    `gorm:"not null;index"`
	ProviderID string    `gorm:"not null;index"`
	Provider   *Provider `gorm:"constraint:OnDelete:CASCADE"`
	Voice      string    `gorm:"not null"`
	Text       string    `gorm:"not null"`
	PCM        []byte    `gorm:"not null"`
	CreatedAt  time.Time
	LastUsedAt time.Time `gorm:"not null"`
}

// Library asset kinds.
var AssetKinds = []string{"music", "jingle", "effect", "voice", "other"}

// LibraryAsset is audio kept once for use in any greeting: hold music, a
// jingle, a sound effect. A greeting that uses one gets its own copy as a kept
// file, so editing or deleting the library never changes a recording.
type LibraryAsset struct {
	ID         string          `gorm:"type:uuid;primaryKey" json:"id"`
	Name       string          `gorm:"not null" json:"name"`
	Ext        string          `gorm:"not null;default:''" json:"ext"` // ".mp3", from the uploaded file
	Kind       string          `gorm:"not null;default:'other'" json:"kind"`
	Tags       JSONB[[]string] `gorm:"not null;default:'[]'" json:"tags"`
	CustomerID *string         `gorm:"type:uuid;index" json:"customer_id"` // only for this customer; nil for everyone
	Customer   *Customer       `gorm:"constraint:OnDelete:CASCADE" json:"-"`
	Mime       string          `gorm:"not null;default:'application/octet-stream'" json:"mime"`
	Size       int             `gorm:"not null;default:0" json:"size"`
	DurationMs int             `gorm:"not null;default:0" json:"duration_ms"`
	Data       []byte          `gorm:"not null" json:"-"`
	// Licence: where it came from and what it allows, so nobody has to guess later.
	Source      string    `gorm:"not null;default:''" json:"source"`
	License     string    `gorm:"not null;default:''" json:"license"`
	Attribution string    `gorm:"not null;default:''" json:"attribution"`
	LicenseURL  string    `gorm:"not null;default:''" json:"license_url"`
	SourceURL   string    `gorm:"not null;default:''" json:"source_url"` // the page it was downloaded from
	Notes       string    `gorm:"not null;default:''" json:"notes"`
	CreatedBy   *string   `gorm:"type:uuid" json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// Filled in for API responses; not columns.
	CreatedByName string `gorm:"-" json:"created_by_name"`
	CustomerName  string `gorm:"-" json:"customer_name"`
	Greetings     int    `gorm:"-" json:"greetings"` // greetings holding a copy
}
