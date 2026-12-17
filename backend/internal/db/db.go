// Package db opens the GORM connection and migrates the schema.
package db

import (
	"context"
	"fmt"
	"log"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
)

// Connect retries for up to a minute so the API can start alongside the database container.
func Connect(ctx context.Context, dsn string) (*gorm.DB, error) {
	deadline := time.Now().Add(time.Minute)
	for {
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
			Logger: logger.New(log.Default(), logger.Config{
				SlowThreshold:             time.Second,
				LogLevel:                  logger.Warn,
				IgnoreRecordNotFoundError: true,
			}),
			TranslateError: true,
		})
		if err == nil {
			sqlDB, _ := db.DB()
			if err = sqlDB.PingContext(ctx); err == nil {
				sqlDB.SetMaxOpenConns(20)
				return db, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("connect to database: %w", err)
		}
		log.Printf("waiting for database: %v", err)
		time.Sleep(2 * time.Second)
	}
}

func Migrate(db *gorm.DB) error {
	// Block kinds are checked in code; clips came after the database check.
	if err := db.Exec(`ALTER TABLE IF EXISTS blocks DROP CONSTRAINT IF EXISTS chk_blocks_kind`).Error; err != nil {
		return err
	}
	if err := db.AutoMigrate(models.All()...); err != nil {
		return err
	}
	// Request statuses are checked in code; an early version had a database check.
	if err := db.Exec(`ALTER TABLE change_requests DROP CONSTRAINT IF EXISTS chk_change_requests_status`).Error; err != nil {
		return err
	}
	// Greetings used to have a single "kind"; it became tags. Carry it over once.
	if db.Migrator().HasColumn(&models.Greeting{}, "kind") {
		if err := db.Exec(`UPDATE greetings SET tags = jsonb_build_array(replace(kind, '_', '-'))
			WHERE kind <> 'custom' AND tags = '[]'::jsonb`).Error; err != nil {
			return err
		}
		if err := db.Migrator().DropColumn(&models.Greeting{}, "kind"); err != nil {
			return err
		}
	}
	if err := backfillTrimmed(db); err != nil {
		return err
	}
	// Greetings made before history existed start with one baseline revision.
	if err := db.Exec(`INSERT INTO revisions (id, greeting_id, number, kind, name, script, provider, voice, settings, variables, tags, added, created_by, created_at, updated_at)
		SELECT gen_random_uuid(), g.id, 1, 'baseline', g.name, g.script, g.provider, g.voice, g.settings, g.variables, g.tags,
			cardinality(string_to_array(g.script, E'\n')), g.updated_by, g.updated_at, g.updated_at
		FROM greetings g WHERE NOT EXISTS (SELECT 1 FROM revisions r WHERE r.greeting_id = g.id)`).Error; err != nil {
		return err
	}
	// blocks.current_take_id -> takes is circular with takes.block_id -> blocks,
	// so GORM can't declare it from the structs; add it once by hand.
	return db.Exec(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'blocks_current_take_fk') THEN
			ALTER TABLE blocks ADD CONSTRAINT blocks_current_take_fk
				FOREIGN KEY (current_take_id) REFERENCES takes(id) ON DELETE SET NULL;
		END IF;
	END $$;`).Error
}

// backfillTrimmed measures the trimmed length of recordings made before
// takes stored it, a batch at a time so the PCM isn't all in memory at once.
func backfillTrimmed(db *gorm.DB) error {
	for {
		var rows []struct {
			TakeID string
			PCM    []byte
		}
		if err := db.Raw(`SELECT a.take_id, a.pcm FROM take_audio a JOIN takes t ON t.id = a.take_id
			WHERE t.status = 'ready' AND t.trimmed_ms = 0 AND t.duration_ms > 0 LIMIT 50`).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			// Fully silent audio isn't trimmed; keep at least 1 ms so it isn't picked again.
			ms := max(1, audio.DurationMs(audio.Trim(r.PCM)))
			if err := db.Exec(`UPDATE takes SET trimmed_ms = ? WHERE id = ?`, ms, r.TakeID).Error; err != nil {
				return err
			}
		}
	}
}
