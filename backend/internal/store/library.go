package store

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
)

// ---- Library: audio kept once, for any greeting ----------------------------------------

// GuessKind picks a kind from a clip's length: short sounds are effects, long
// ones music, the rest jingles.
func GuessKind(durationMs int) string {
	switch {
	case durationMs <= 3000:
		return "effect"
	case durationMs >= 30000:
		return "music"
	default:
		return "jingle"
	}
}

// AssetName splits an uploaded file name into a display name and extension.
func AssetName(filename string) (name, ext string) {
	filename = path.Base(strings.TrimSpace(filename))
	ext = strings.ToLower(path.Ext(filename))
	return strings.TrimSpace(strings.TrimSuffix(filename, path.Ext(filename))), ext
}

func (s *Store) ListAssets(ctx context.Context) ([]models.LibraryAsset, error) {
	db := s.db.WithContext(ctx)
	out := []models.LibraryAsset{}
	if err := db.Omit("data").Order("lower(name)").Find(&out).Error; err != nil {
		return nil, err
	}
	var counts []struct {
		AssetID string
		N       int
	}
	if err := db.Model(&models.File{}).Select("asset_id, count(DISTINCT greeting_id) AS n").
		Where("asset_id IS NOT NULL").Group("asset_id").Scan(&counts).Error; err != nil {
		return nil, err
	}
	uses := map[string]int{}
	for _, c := range counts {
		uses[c.AssetID] = c.N
	}
	var customers []models.Customer
	if err := db.Select("id", "name").Find(&customers).Error; err != nil {
		return nil, err
	}
	cnames := map[string]string{}
	for _, c := range customers {
		cnames[c.ID] = c.Name
	}
	names := s.userNames(ctx)
	for i := range out {
		a := &out[i]
		a.Greetings, a.CreatedByName = uses[a.ID], nameOf(names, a.CreatedBy)
		if a.CustomerID != nil {
			a.CustomerName = cnames[*a.CustomerID]
		}
	}
	return out, nil
}

func (s *Store) GetAsset(ctx context.Context, id string) (models.LibraryAsset, error) {
	var a models.LibraryAsset
	err := s.db.WithContext(ctx).First(&a, "id = ?", id).Error
	return a, notFound(err, "library audio")
}

// AssetInput is what can be set on library audio; nil leaves a field as it is.
type AssetInput struct {
	Name        *string   `json:"name"`
	Kind        *string   `json:"kind"`
	Tags        *[]string `json:"tags"`
	CustomerID  *string   `json:"customer_id"` // "" for everyone
	Source      *string   `json:"source"`
	License     *string   `json:"license"`
	Attribution *string   `json:"attribution"`
	LicenseURL  *string   `json:"license_url"`
	SourceURL   *string   `json:"source_url"`
	Notes       *string   `json:"notes"`
}

func (in AssetInput) apply(db *gorm.DB, a *models.LibraryAsset) error {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = strings.TrimSpace(*v)
		}
	}
	set(&a.Name, in.Name)
	set(&a.Source, in.Source)
	set(&a.License, in.License)
	set(&a.Attribution, in.Attribution)
	set(&a.LicenseURL, in.LicenseURL)
	set(&a.SourceURL, in.SourceURL)
	for _, u := range []string{a.LicenseURL, a.SourceURL} {
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("%w: links must start with https://", ErrInvalid)
		}
	}
	set(&a.Notes, in.Notes)
	if a.Name == "" {
		return fmt.Errorf("%w: give the audio a name", ErrInvalid)
	}
	if in.Kind != nil {
		a.Kind = *in.Kind
	}
	if !slices.Contains(models.AssetKinds, a.Kind) {
		return fmt.Errorf("%w: kind must be one of %s", ErrInvalid, strings.Join(models.AssetKinds, ", "))
	}
	if in.Tags != nil {
		tags := []string{}
		for _, t := range *in.Tags {
			if t = strings.ToLower(strings.TrimSpace(t)); t != "" && !slices.Contains(tags, t) {
				tags = append(tags, t)
			}
		}
		a.Tags.V = tags
	}
	if a.Tags.V == nil {
		a.Tags.V = []string{}
	}
	if in.CustomerID != nil {
		if *in.CustomerID == "" {
			a.CustomerID = nil
		} else {
			var n int64
			if err := db.Model(&models.Customer{}).Where("id = ?", *in.CustomerID).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("%w: no such customer", ErrInvalid)
			}
			id := *in.CustomerID
			a.CustomerID = &id
		}
	}
	return nil
}

// AddAsset stores new library audio; a has its data, mime and length set.
func (s *Store) AddAsset(ctx context.Context, a *models.LibraryAsset, in AssetInput, userID string) error {
	if len(a.Data) == 0 {
		return fmt.Errorf("%w: the file is empty", ErrInvalid)
	}
	db := s.db.WithContext(ctx)
	if err := in.apply(db, a); err != nil {
		return err
	}
	a.ID, a.CreatedBy, a.Size = uuid.NewString(), &userID, len(a.Data)
	return db.Create(a).Error
}

func (s *Store) UpdateAsset(ctx context.Context, id string, in AssetInput) (models.LibraryAsset, error) {
	db := s.db.WithContext(ctx)
	var a models.LibraryAsset
	if err := db.Omit("data").First(&a, "id = ?", id).Error; err != nil {
		return a, notFound(err, "library audio")
	}
	if err := in.apply(db, &a); err != nil {
		return a, err
	}
	if err := db.Model(&a).Select("name", "kind", "tags", "customer_id", "source", "license", "attribution", "license_url", "source_url", "notes", "updated_at").Updates(&a).Error; err != nil {
		return a, err
	}
	if a.CustomerID != nil {
		db.Model(&models.Customer{}).Where("id = ?", *a.CustomerID).Pluck("name", &a.CustomerName)
	}
	return a, nil
}

// DeleteAsset removes library audio. Greetings keep their copies.
func (s *Store) DeleteAsset(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Delete(&models.LibraryAsset{}, "id = ?", id).Error
}

// UseAsset gives a greeting its own copy of library audio as a kept file, or
// returns the copy it already has.
func (s *Store) UseAsset(ctx context.Context, greetingID, assetID, userID string) (models.File, error) {
	var f models.File
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var g models.Greeting
		if err := tx.Select("id", "customer_id").First(&g, "id = ?", greetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var a models.LibraryAsset
		if err := tx.First(&a, "id = ?", assetID).Error; err != nil {
			return notFound(err, "library audio")
		}
		if a.CustomerID != nil && (g.CustomerID == nil || *g.CustomerID != *a.CustomerID) {
			return fmt.Errorf("%w: %s is kept for another customer", ErrInvalid, a.Name)
		}
		err := tx.Omit("data").Where("greeting_id = ? AND asset_id = ?", greetingID, assetID).Order("created_at").First(&f).Error
		if err == nil {
			return nil
		}
		if err != gorm.ErrRecordNotFound {
			return err
		}
		name := a.Name
		if a.Ext != "" && !strings.EqualFold(path.Ext(name), a.Ext) {
			name += a.Ext
		}
		if name, err = s.uniqueFileName(tx, greetingID, name); err != nil {
			return err
		}
		id := a.ID
		f = models.File{ID: uuid.NewString(), GreetingID: greetingID, Name: name, Source: "Library", Mime: a.Mime,
			Size: len(a.Data), DurationMs: a.DurationMs, Data: a.Data, CreatedBy: &userID, AssetID: &id}
		return tx.Create(&f).Error
	})
	f.Data = nil
	return f, err
}

// SaveFileToLibrary keeps a greeting's file in the library, for everyone, and
// marks the file as that library audio.
func (s *Store) SaveFileToLibrary(ctx context.Context, fileID, userID string) (models.LibraryAsset, error) {
	var a models.LibraryAsset
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var f models.File
		if err := tx.First(&f, "id = ?", fileID).Error; err != nil {
			return notFound(err, "file")
		}
		if f.AssetID != nil {
			var n int64
			if err := tx.Model(&models.LibraryAsset{}).Where("id = ?", *f.AssetID).Count(&n).Error; err != nil {
				return err
			}
			if n > 0 {
				return fmt.Errorf("%w: %s is already in the library", ErrConflict, f.Name)
			}
		}
		name, ext := AssetName(f.Name)
		a = models.LibraryAsset{Ext: ext, Kind: GuessKind(f.DurationMs), Mime: f.Mime, DurationMs: f.DurationMs, Data: f.Data,
			Source: "Saved from a greeting"}
		if err := (AssetInput{Name: &name}).apply(tx, &a); err != nil {
			return err
		}
		a.ID, a.CreatedBy, a.Size = uuid.NewString(), &userID, len(a.Data)
		if err := tx.Create(&a).Error; err != nil {
			return err
		}
		return tx.Model(&models.File{}).Where("id = ?", f.ID).Update("asset_id", a.ID).Error
	})
	a.Data = nil
	return a, err
}
