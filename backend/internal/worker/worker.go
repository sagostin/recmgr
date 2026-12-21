// Package worker turns pending takes into audio.
package worker

import (
	"context"
	"log"
	"sync"
	"time"

	"recording-manager/internal/audio"
	"recording-manager/internal/models"
	"recording-manager/internal/store"
	"recording-manager/internal/tts"
)

type Worker struct {
	store  *store.Store
	ffmpeg audio.FFmpeg
	kick   chan struct{}
}

func New(s *store.Store, f audio.FFmpeg) *Worker {
	return &Worker{store: s, ffmpeg: f, kick: make(chan struct{}, 1)}
}

// Kick wakes an idle worker after new takes are queued.
func (w *Worker) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (w *Worker) Run(ctx context.Context, n int) {
	if err := w.store.ResetStuckTakes(ctx); err != nil {
		log.Printf("worker: reset stuck takes: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.loop(ctx)
		}()
	}
	wg.Wait()
}

func (w *Worker) loop(ctx context.Context) {
	for ctx.Err() == nil {
		t, err := w.store.ClaimTake(ctx)
		if err != nil {
			log.Printf("worker: claim: %v", err)
		}
		if t == nil {
			select {
			case <-ctx.Done():
				return
			case <-w.kick:
			case <-time.After(2 * time.Second):
			}
			continue
		}
		w.process(ctx, t)
		w.Kick() // let a sibling pick up the next one promptly
	}
}

func (w *Worker) process(ctx context.Context, t *models.Take) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	pcm, err := w.synthesize(ctx, t)
	if err == nil {
		err = w.store.CompleteTake(ctx, t, pcm)
	}
	if err != nil {
		log.Printf("worker: take %s (%s): %v", t.ID, t.Provider, err)
		if ferr := w.store.FailTake(context.Background(), t.ID, err); ferr != nil {
			log.Printf("worker: mark failed: %v", ferr)
		}
	}
}

func (w *Worker) synthesize(ctx context.Context, t *models.Take) ([]byte, error) {
	a, err := w.store.TTSAdapter(ctx, t.Provider, t.Model)
	if err != nil {
		return nil, err
	}
	out, err := a.Synthesize(ctx, tts.Request{Text: t.Text, Voice: t.Voice, Model: t.Model, Instructions: t.Instructions, Speed: t.Speed, PrevText: t.PrevText, NextText: t.NextText})
	if err != nil {
		return nil, err
	}
	return w.ffmpeg.Decode(ctx, out.Data, out.RawRate)
}
