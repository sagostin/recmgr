package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// ---- Projects ------------------------------------------------------------------------

type ProjectView struct {
	models.Project
	CustomerName  string    `json:"customer_name"`
	GreetingCount int       `json:"greeting_count"`
	SpeechBlocks  int       `json:"speech_blocks"`
	Recorded      int       `json:"recorded"`
	LastActivity  time.Time `json:"last_activity"`
}

// ListProjects lists projects; customerID "" means all, "none" those without a customer.
func (s *Store) ListProjects(ctx context.Context, customerID string) ([]ProjectView, error) {
	q := s.projectQuery(ctx)
	switch customerID {
	case "":
	case "none":
		q = q.Where("p.customer_id IS NULL")
	default:
		q = q.Where("p.customer_id = ?", customerID)
	}
	out := []ProjectView{}
	return out, q.Scan(&out).Error
}

func (s *Store) GetProject(ctx context.Context, id string) (ProjectView, error) {
	var out []ProjectView
	if err := s.projectQuery(ctx).Where("p.id = ?", id).Scan(&out).Error; err != nil {
		return ProjectView{}, err
	}
	if len(out) == 0 {
		return ProjectView{}, fmt.Errorf("project %w", ErrNotFound)
	}
	return out[0], nil
}

func (s *Store) projectQuery(ctx context.Context) *gorm.DB {
	return s.db.WithContext(ctx).Table("projects p").
		Select(`p.*, COALESCE(c.name, '') AS customer_name,
			(SELECT count(*) FROM greetings g WHERE g.project_id = p.id) AS greeting_count,
			(SELECT count(*) FROM blocks b JOIN greetings g ON g.id = b.greeting_id WHERE g.project_id = p.id AND b.deleted_at IS NULL AND b.kind = 'speech') AS speech_blocks,
			(SELECT count(*) FROM blocks b JOIN greetings g ON g.id = b.greeting_id WHERE g.project_id = p.id AND b.deleted_at IS NULL AND b.kind = 'speech' AND b.current_take_id IS NOT NULL) AS recorded,
			GREATEST(p.updated_at, COALESCE((SELECT max(g.updated_at) FROM greetings g WHERE g.project_id = p.id), p.updated_at)) AS last_activity`).
		Joins("LEFT JOIN customers c ON c.id = p.customer_id").
		Order("lower(COALESCE(c.name, '')), lower(p.name)")
}

type ProjectInput struct {
	CustomerID  *string `json:"customer_id"` // "" = no customer
	Name        *string `json:"name"`
	Description *string `json:"description"`
}

func emptyToNil(p *string) *string {
	if p == nil || *p == "" {
		return nil
	}
	v := *p
	return &v
}

// SaveProject creates (id "") or updates a project. Moving a project to another
// customer takes its greetings along.
func (s *Store) SaveProject(ctx context.Context, id string, in ProjectInput, userID string) (string, error) {
	created := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p models.Project
		if id != "" {
			if err := tx.Clauses(forUpdate).First(&p, "id = ?", id).Error; err != nil {
				return notFound(err, "project")
			}
		} else {
			p.ID, p.CreatedBy = uuid.NewString(), &userID
			id = p.ID
			created = true
		}
		if in.Name != nil {
			p.Name = strings.TrimSpace(*in.Name)
		}
		if p.Name == "" {
			return fmt.Errorf("%w: name is required", ErrInvalid)
		}
		if in.Description != nil {
			p.Description = strings.TrimSpace(*in.Description)
		}
		if in.CustomerID != nil {
			p.CustomerID = emptyToNil(in.CustomerID)
			if p.CustomerID != nil {
				if err := tx.Select("id").First(&models.Customer{}, "id = ?", *p.CustomerID).Error; err != nil {
					return notFound(err, "customer")
				}
			}
		}
		if created {
			return tx.Create(&p).Error
		}
		if err := tx.Model(&p).Select("customer_id", "name", "description", "updated_at").Updates(&p).Error; err != nil {
			return err
		}
		return tx.Model(&models.Greeting{}).Where("project_id = ?", p.ID).Update("customer_id", p.CustomerID).Error
	})
	return id, err
}

// DeleteProject removes a project. Its greetings are kept (unlinked) unless withGreetings.
func (s *Store) DeleteProject(ctx context.Context, id string, withGreetings bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if withGreetings {
			if err := tx.Delete(&models.Greeting{}, "project_id = ?", id).Error; err != nil {
				return err
			}
		}
		res := tx.Delete(&models.Project{}, "id = ?", id)
		if res.Error == nil && res.RowsAffected == 0 {
			return fmt.Errorf("project %w", ErrNotFound)
		}
		return res.Error
	})
}

// placeGreeting keeps a greeting's customer and project consistent: a project
// decides the customer; changing only the customer leaves a project that no
// longer matches.
func placeGreeting(tx *gorm.DB, g *models.Greeting, customerID, projectID *string) error {
	if customerID != nil {
		g.CustomerID = emptyToNil(customerID)
	}
	if projectID != nil {
		g.ProjectID = emptyToNil(projectID)
	}
	if g.ProjectID == nil {
		return nil
	}
	var p models.Project
	if err := tx.First(&p, "id = ?", *g.ProjectID).Error; err != nil {
		return notFound(err, "project")
	}
	if projectID != nil || customerID == nil {
		g.CustomerID = p.CustomerID
		return nil
	}
	// Only the customer changed: drop a project that belongs elsewhere.
	if (p.CustomerID == nil) != (g.CustomerID == nil) || (p.CustomerID != nil && *p.CustomerID != *g.CustomerID) {
		g.ProjectID = nil
	}
	return nil
}

// ---- Copying ------------------------------------------------------------------------

// CopyOptions says where copies (or moved greetings) go.
type CopyOptions struct {
	CustomerID *string `json:"customer_id"` // nil = keep; "" = no customer
	ProjectID  *string `json:"project_id"`  // nil = none for copies / keep for moves; "" = none
	Name       string  `json:"name"`        // single greeting only
	// Recordings copies each block's current recording and kept files, so the
	// copy is ready to export. Blocks whose text changes are marked out of date.
	Recordings bool `json:"recordings"`
	// FillVariables refills {{company}}, {{phone}}… from the target customer.
	FillVariables bool `json:"fill_variables"`
	Move          bool `json:"move"`
}

var varRe = regexp.MustCompile(`\{\{\s*([\w.-]+)\s*\}\}`)

// customerVariables are the values a customer's profile supplies to scripts.
func customerVariables(c models.Customer) map[string]string {
	p := c.Profile.V
	return map[string]string{
		"company": c.Name, "phone": p.Phone, "email": p.Email, "website": p.Website,
		"address": p.Address, "business_hours": p.BusinessHours,
	}
}

// fillMissingVariables sets {{company}}, {{phone}}… that the script uses but the greeting
// has no value for, from its customer. Values already set are left alone.
func fillMissingVariables(tx *gorm.DB, g *models.Greeting) error {
	if g.CustomerID == nil {
		return nil
	}
	var missing bool
	for _, m := range varRe.FindAllStringSubmatch(g.Script, -1) {
		if _, has := g.Variables.V[m[1]]; !has {
			missing = true
		}
	}
	if !missing {
		return nil
	}
	var c models.Customer
	if err := tx.First(&c, "id = ?", *g.CustomerID).Error; err != nil {
		return notFound(err, "customer")
	}
	if g.Variables.V == nil {
		g.Variables.V = map[string]string{}
	}
	vals := customerVariables(c)
	for _, m := range varRe.FindAllStringSubmatch(g.Script, -1) {
		if _, has := g.Variables.V[m[1]]; !has && vals[m[1]] != "" {
			g.Variables.V[m[1]] = vals[m[1]]
		}
	}
	return nil
}

func fillVariables(g *models.Greeting, c models.Customer) {
	if g.Variables.V == nil {
		g.Variables.V = map[string]string{}
	}
	used := map[string]bool{}
	for _, m := range varRe.FindAllStringSubmatch(g.Script, -1) {
		used[m[1]] = true
	}
	for k, v := range customerVariables(c) {
		_, has := g.Variables.V[k]
		if v != "" && (has || used[k]) {
			g.Variables.V[k] = v
		}
	}
}

// CopyGreetings copies or moves greetings; it returns the resulting greeting ids.
func (s *Store) CopyGreetings(ctx context.Context, ids []string, opt CopyOptions, userID string) ([]string, error) {
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: choose at least one greeting", ErrInvalid)
	}
	out := []string{}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var target *models.Customer
		if opt.ProjectID != nil && *opt.ProjectID != "" {
			var p models.Project
			if err := tx.First(&p, "id = ?", *opt.ProjectID).Error; err != nil {
				return notFound(err, "project")
			}
			cid := ""
			if p.CustomerID != nil {
				cid = *p.CustomerID
			}
			opt.CustomerID = &cid
		}
		if opt.CustomerID != nil && *opt.CustomerID != "" {
			var c models.Customer
			if err := tx.First(&c, "id = ?", *opt.CustomerID).Error; err != nil {
				return notFound(err, "customer")
			}
			target = &c
		}
		for _, id := range ids {
			if opt.Move {
				if err := s.moveGreeting(tx, id, opt, target, userID); err != nil {
					return err
				}
				out = append(out, id)
				continue
			}
			name := ""
			if len(ids) == 1 {
				name = opt.Name
			}
			nid, err := s.copyGreeting(tx, id, opt, target, name, userID)
			if err != nil {
				return err
			}
			out = append(out, nid)
		}
		return nil
	})
	return out, err
}

func (s *Store) moveGreeting(tx *gorm.DB, id string, opt CopyOptions, target *models.Customer, userID string) error {
	var g models.Greeting
	if err := tx.Clauses(forUpdate).First(&g, "id = ?", id).Error; err != nil {
		return notFound(err, "greeting")
	}
	project := opt.ProjectID
	if project == nil && opt.CustomerID != nil {
		none := ""
		project = &none // a new customer means the old project no longer fits
	}
	if err := placeGreeting(tx, &g, opt.CustomerID, project); err != nil {
		return err
	}
	if opt.FillVariables && target != nil {
		fillVariables(&g, *target)
	}
	g.UpdatedBy = &userID
	if err := tx.Model(&g).Select("customer_id", "project_id", "variables", "updated_by", "updated_at").Updates(&g).Error; err != nil {
		return err
	}
	return s.record(tx, &g, models.RevEdit, "", nil, userID)
}

// copyGreeting copies one greeting inside tx and returns the new id.
func (s *Store) copyGreeting(tx *gorm.DB, id string, opt CopyOptions, target *models.Customer, name, userID string) (string, error) {
	var g models.Greeting
	if err := tx.First(&g, "id = ?", id).Error; err != nil {
		return "", notFound(err, "greeting")
	}
	srcName, srcCustomer, srcProject := g.Name, g.CustomerID, g.ProjectID
	newID := uuid.NewString()
	g.ID, g.CreatedAt, g.UpdatedAt, g.Version = newID, time.Time{}, time.Time{}, 1
	g.SourceGreetingID = &id
	g.CreatedBy, g.UpdatedBy = &userID, &userID
	project := opt.ProjectID
	if project == nil {
		none := ""
		project = &none
		if opt.CustomerID == nil {
			project = g.ProjectID // a plain duplicate stays in its project
		}
	}
	if err := placeGreeting(tx, &g, opt.CustomerID, project); err != nil {
		return "", err
	}
	same := func(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
	if name = strings.TrimSpace(name); name != "" {
		g.Name = name
	} else if same(srcCustomer, g.CustomerID) && same(srcProject, g.ProjectID) {
		g.Name += " (copy)" // side by side with the original
	}
	if opt.FillVariables && target != nil {
		fillVariables(&g, *target)
	}
	if err := tx.Create(&g).Error; err != nil {
		return "", err
	}
	if err := copyPronunciations(tx, "greeting_id", id, newID); err != nil {
		return "", err
	}
	if !opt.Recordings {
		if err := s.saveScript(tx, &g, g.Script, false, userID); err != nil {
			return "", err
		}
		// Clips are part of the script, so the files they play come along, as
		// do the files on its tracks.
		clips := layerFileNames(tx, id)
		for _, sec := range script.Parse(g.Script) {
			for _, b := range sec.Blocks {
				if b.Kind == script.KindClip {
					clips = append(clips, b.Text)
				}
			}
		}
		if len(clips) > 0 {
			if err := tx.Exec(`INSERT INTO files (id, greeting_id, name, source, mime, size, duration_ms, data, created_by, created_at, asset_id)
				SELECT gen_random_uuid(), ?, name, source, mime, size, duration_ms, data, created_by, created_at, asset_id FROM files WHERE greeting_id = ? AND name IN ?`, newID, id, clips).Error; err != nil {
				return "", err
			}
		}
	} else {
		var blocks []models.Block
		if err := tx.Where("greeting_id = ?", id).Order("section_index, position").Find(&blocks).Error; err != nil {
			return "", err
		}
		for _, b := range blocks {
			oldTake := b.CurrentTakeID
			b.ID, b.GreetingID, b.CurrentTakeID, b.CreatedAt = uuid.NewString(), newID, nil, time.Time{}
			if err := tx.Create(&b).Error; err != nil {
				return "", err
			}
			if oldTake == nil {
				continue
			}
			var t models.Take
			if err := tx.First(&t, "id = ?", *oldTake).Error; err != nil {
				return "", err
			}
			t.ID, t.BlockID = uuid.NewString(), b.ID
			if err := tx.Create(&t).Error; err != nil {
				return "", err
			}
			if err := tx.Exec(`INSERT INTO take_audio (take_id, pcm) SELECT ?, pcm FROM take_audio WHERE take_id = ?`, t.ID, *oldTake).Error; err != nil {
				return "", err
			}
			if err := tx.Model(&b).Update("current_take_id", t.ID).Error; err != nil {
				return "", err
			}
		}
		if err := tx.Exec(`INSERT INTO files (id, greeting_id, name, source, mime, size, duration_ms, data, created_by, created_at, asset_id)
			SELECT gen_random_uuid(), ?, name, source, mime, size, duration_ms, data, created_by, created_at, asset_id FROM files WHERE greeting_id = ?`, newID, id).Error; err != nil {
			return "", err
		}
	}
	if err := copyLayers(tx, id, newID); err != nil {
		return "", err
	}
	note := "Copied from " + srcName
	if target != nil && srcCustomer != nil && *srcCustomer != target.ID {
		var from models.Customer
		if tx.Select("name").First(&from, "id = ?", *srcCustomer).Error == nil {
			note += " (" + from.Name + ")"
		}
	}
	return newID, s.record(tx, &g, models.RevCreated, note, nil, userID)
}

// DuplicateGreeting copies a greeting with its recordings.
func (s *Store) DuplicateGreeting(ctx context.Context, id, name string, customerID *string, userID string) (string, error) {
	opt := CopyOptions{CustomerID: customerID, Name: name, Recordings: true}
	if customerID != nil {
		opt.FillVariables = true
	}
	ids, err := s.CopyGreetings(ctx, []string{id}, opt, userID)
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

type CloneInput struct {
	CustomerID    *string `json:"customer_id"` // nil = same customer
	Name          string  `json:"name"`
	Recordings    bool    `json:"recordings"`
	FillVariables bool    `json:"fill_variables"`
}

// CloneProject copies a project and all its greetings, e.g. to start another
// customer from a proven set.
func (s *Store) CloneProject(ctx context.Context, id string, in CloneInput, userID string) (string, error) {
	var src models.Project
	if err := s.db.WithContext(ctx).First(&src, "id = ?", id).Error; err != nil {
		return "", notFound(err, "project")
	}
	cid := in.CustomerID
	if cid == nil {
		cid = src.CustomerID
		if cid == nil {
			none := ""
			cid = &none
		}
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = src.Name
		if in.CustomerID == nil {
			name += " (copy)"
		}
	}
	newID := uuid.NewString()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p := models.Project{ID: newID, CustomerID: emptyToNil(cid), Name: name, Description: src.Description, SourceProjectID: &src.ID, CreatedBy: &userID}
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		if err := copyPronunciations(tx, "project_id", src.ID, newID); err != nil {
			return err
		}
		var target *models.Customer
		if p.CustomerID != nil {
			var c models.Customer
			if err := tx.First(&c, "id = ?", *p.CustomerID).Error; err != nil {
				return notFound(err, "customer")
			}
			target = &c
		}
		var ids []string
		if err := tx.Model(&models.Greeting{}).Where("project_id = ?", id).Order("lower(name)").Pluck("id", &ids).Error; err != nil {
			return err
		}
		opt := CopyOptions{CustomerID: cid, ProjectID: &newID, Recordings: in.Recordings, FillVariables: in.FillVariables}
		for _, gid := range ids {
			if _, err := s.copyGreeting(tx, gid, opt, target, "", userID); err != nil {
				return err
			}
		}
		return nil
	})
	return newID, err
}

// ---- Files ----------------------------------------------------------------------------

func (s *Store) AddFile(ctx context.Context, f *models.File, userID string) error {
	if len(f.Data) == 0 {
		return fmt.Errorf("%w: the file is empty", ErrInvalid)
	}
	if _, err := s.getGreeting(ctx, f.GreetingID); err != nil {
		return err
	}
	name, err := s.uniqueFileName(s.db.WithContext(ctx), f.GreetingID, f.Name)
	if err != nil {
		return err
	}
	f.ID, f.CreatedBy, f.Size, f.Name = uuid.NewString(), &userID, len(f.Data), name
	return s.db.WithContext(ctx).Create(f).Error
}

func (s *Store) ListFiles(ctx context.Context, greetingID string) ([]models.File, error) {
	out := []models.File{}
	db := s.db.WithContext(ctx)
	if err := db.Omit("data").Where("greeting_id = ?", greetingID).Order("created_at").Find(&out).Error; err != nil {
		return nil, err
	}
	uses, err := greetingFileUses(db, greetingID, out)
	if err != nil {
		return nil, err
	}
	names := s.userNames(ctx)
	for i := range out {
		out[i].CreatedByName = nameOf(names, out[i].CreatedBy)
		out[i].Uses = uses[out[i].ID]
	}
	return out, nil
}

// greetingFileUses loads what the greeting plays and counts it per file.
func greetingFileUses(db *gorm.DB, greetingID string, files []models.File) (map[string]models.FileUses, error) {
	var blocks []models.Block
	if err := db.Select("id", "kind", "text").Where("greeting_id = ? AND kind = ?", greetingID, script.KindClip).Find(&blocks).Error; err != nil {
		return nil, err
	}
	var layers []models.Layer
	if err := db.Select("id", "file_id").Where("greeting_id = ?", greetingID).Find(&layers).Error; err != nil {
		return nil, err
	}
	return fileUses(files, blocks, layers), nil
}

// fileUses counts, per file id, the clip blocks and layers that play it. A clip
// names its file, and when two files share a name the older one plays (as in
// clipFiles), so files must come oldest first.
func fileUses(files []models.File, blocks []models.Block, layers []models.Layer) map[string]models.FileUses {
	byName := map[string]string{}
	for _, f := range files {
		if n := script.ClipName(f.Name); byName[n] == "" {
			byName[n] = f.ID
		}
	}
	out := map[string]models.FileUses{}
	for _, b := range blocks {
		if id := byName[b.Text]; b.Kind == script.KindClip && id != "" {
			u := out[id]
			u.Clips++
			out[id] = u
		}
	}
	for _, l := range layers {
		u := out[l.FileID]
		u.Layers++
		out[l.FileID] = u
	}
	return out
}

func (s *Store) GetFile(ctx context.Context, id string) (models.File, error) {
	var f models.File
	err := s.db.WithContext(ctx).First(&f, "id = ?", id).Error
	return f, notFound(err, "file")
}

// DeleteFile removes a kept file. One the greeting still plays on a track is
// refused unless force is set; then its tracks go with it. Clip blocks are part
// of the script, so they must be removed first (the timeline does that) even
// when forced: deleting the file would leave the script naming nothing.
func (s *Store) DeleteFile(ctx context.Context, id string, force bool, userID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var f models.File
		if err := tx.Omit("data").First(&f, "id = ?", id).Error; err != nil {
			return notFound(err, "file")
		}
		var g models.Greeting
		if err := tx.Clauses(forUpdate).First(&g, "id = ?", f.GreetingID).Error; err != nil {
			return notFound(err, "greeting")
		}
		var files []models.File
		if err := tx.Omit("data").Where("greeting_id = ?", f.GreetingID).Order("created_at").Find(&files).Error; err != nil {
			return err
		}
		uses, err := greetingFileUses(tx, f.GreetingID, files)
		if err != nil {
			return err
		}
		u := uses[f.ID]
		if u.Clips > 0 {
			return fmt.Errorf("%w: %s is used by %d clip block%s in the script; remove %s first", ErrConflict, f.Name, u.Clips, plural(u.Clips), map[bool]string{true: "it", false: "them"}[u.Clips == 1])
		}
		if u.Layers > 0 && !force {
			return fmt.Errorf("%w: %s plays on %d track%s", ErrConflict, f.Name, u.Layers, plural(u.Layers))
		}
		if u.Layers > 0 {
			if err := tx.Where("file_id = ?", f.ID).Delete(&models.Layer{}).Error; err != nil {
				return err
			}
			if err := touch(tx, f.GreetingID, userID); err != nil {
				return err
			}
			if err := s.record(tx, &g, models.RevTimeline, "Deleted "+shorten(f.Name, 40)+" and its tracks", nil, userID); err != nil {
				return err
			}
		}
		return tx.Delete(&models.File{}, "id = ?", f.ID).Error
	})
}
