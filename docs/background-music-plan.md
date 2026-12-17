# Plan: background music and ducking

Status: built, in a more general form than proposed below. The README's "Tracks under the voice" and "Audio library" sections describe it as it works now. This document is kept as the design record.

## What was built, and how it differs

- **Tracks instead of one music setting.** A greeting has any number of `Layer` rows (one per clip on the Tracks lane), not a single `MusicSettings` in `Settings`. Each layer points at a kept `File` and has its own volume, fades, loop, mute and ducking (depth, attack, release, and optionally ducking under the tracks above it). Layers are anchored to the block before them (`AnchorBlockID` + `OffsetMs`), so they keep their place when the script changes.
- **The duck is still an envelope from the layout,** as proposed: speech spans from `audio.Layout` become dips, and gaps shorter than a hold time stay ducked (`store/layers.go`, `audio/mix.go`). Presets are Subtle, Standard, Strong and Under voice only.
- **Intro and outro** are the greeting's Before / After the voice settings rather than per-track handles.
- **The library is `LibraryAsset`,** not `MusicTrack`. It holds any audio (music, jingles, effects), for everyone or one customer, with source, licence, credit, licence URL and source URL. Adding an asset to a greeting copies it into a kept `File` with `asset_id`, so library edits never change a greeting.
- **One render path.** Playback, downloads, section audio, share links and review snapshots all get the mix. Per-block exports stay voice only.

Not built yet: "Hear as phone" (playing the µ-law export on the Timeline), on-hold loops with a repeated message, and royalty-free tracks shipped in the box. Track layers already cover per-section music and a different bed per section.

The original proposal follows.

## What it does

A greeting can have a music bed under the voice. The music plays at a set level, dips (ducks) while someone is speaking, and comes back up in pauses. It can play on its own for a moment before the first word (intro) and after the last (outro), with fades at both ends.

## Why duck from the timeline, not with a compressor

The usual way to duck is a sidechain compressor (ffmpeg `sidechaincompress`): it listens to the voice and turns the music down when it hears it. We don't need to listen, because we already know where every word is. `audio.Layout` (added for the Timeline) gives the exact start and length of every speech span in the export.

So the duck is a **gain envelope built from the layout**:

- Each speech span becomes a dip to `duck_db` below the bed level.
- The dip starts `lookahead_ms` before the voice (so the first syllable isn't masked), ramps down over `attack_ms`, and ramps back up over `release_ms` after the voice ends.
- Two speech spans closer than `attack + release + hold` merge into one dip, so the music doesn't pump up in the 300 ms gaps between blocks. Explicit `[pause 2s]` tags are longer, so the music swells in them, which is usually what you want.

This approach has four benefits:

- It's deterministic: the same greeting always renders the same.
- It's testable in Go with no ffmpeg graph.
- It matches the waveform and envelope drawn on the Timeline sample for sample.
- It isn't fooled by breaths or by silence the provider adds.

## Data

No new tables for the greeting side: music settings go in the `Settings` JSONB, so revisions snapshot them for free and restoring a version restores its music.

```go
type MusicSettings struct {
	TrackID     string  `json:"track_id"`     // "" = no music
	BedDb       float64 `json:"bed_db"`       // music level with no speech, e.g. -18
	DuckDb      float64 `json:"duck_db"`      // extra drop under speech, e.g. -14
	AttackMs    int     `json:"attack_ms"`    // 150
	ReleaseMs   int     `json:"release_ms"`   // 500
	LookaheadMs int     `json:"lookahead_ms"` // 120
	HoldMs      int     `json:"hold_ms"`      // 400: gaps shorter than this stay ducked
	IntroMs     int     `json:"intro_ms"`     // music alone before the first word
	OutroMs     int     `json:"outro_ms"`     // music alone after the last word
	FadeInMs    int     `json:"fade_in_ms"`
	FadeOutMs   int     `json:"fade_out_ms"`
	OffsetMs    int     `json:"offset_ms"`    // where in the track to start
	Sections    bool    `json:"sections"`     // also under per-section exports
}
// Settings gains: Music MusicSettings `json:"music"`
```

Changing music doesn't make blocks out of date: it's a mix setting, not part of a block's `Spec`.

A music library is a new table, `MusicTrack`. It holds:

- `id`, `name`, and `customer_id` (null means shared by everyone).
- `source` and `license` (free text: "Purchased from X, licence #…"). On-hold and IVR music needs a licence, so the field is shown wherever the track is picked.
- `duration_ms`, plus the PCM in its own table, as takes do with `TakeAudio`.

Tracks are decoded on upload with `FFmpeg.Decode`. They're stored like everything else, as mono 24 kHz: the exports are mono telephony formats anyway, and one sample format keeps mixing trivial.

## Rendering

1. Add `store.Render(ctx, greetingID, section)`, and move all three callers of `store.Assemble` onto it: the editor audio, the share page (`api/shares.go`) and split export (`store/export.go`). Then customers on a share link hear the same mix the team does.
2. `Render` assembles the voice, then mixes in the music if `TrackID` is set and the scope allows it:
   - Shift the voice by `IntroMs` and extend the end by `OutroMs`.
   - Loop the track from `OffsetMs` to that length, with a short crossfade at the loop point.
   - Multiply by `bed gain × duck envelope × fades`.
   - Sum with the voice, then apply a soft limiter so peaks don't clip before `loudnorm`.
3. Per-block exports never get music: they're IVR prompts that get stitched together elsewhere.
4. `audio.Layout` takes the intro offset into account, so the Timeline stays exact.

New in `internal/audio`: `DuckEnvelope(spans, MusicSettings, totalMs) []float32` (or keyframes), `LoopTo(pcm, samples, offset)`, `Mix(voice, music, gains)`. The envelope builder and mixer get table tests (span merging, ramps, intro shift, clipping).

## Timeline UI

- A **Music** lane under Voice. It shows the track's waveform scaled by its gain, and the duck envelope as a line over it, so you can see the music dip under each block.
- Handles to drag the intro and outro. A volume control for the bed and one for the duck depth, with presets: Subtle (−22/−10), Standard (−18/−14), Under voice only (−∞ bed, music only in pauses and the intro and outro).
- The timeline response gains `music: { track, peaks, envelope: [{ms, gain}] }`, computed by the same code that renders.
- Picking a track opens the library: shared tracks, the customer's own tracks, and an upload button. Licence notes are shown inline.
- Changing a setting re-renders the preview. That's cheap because the voice takes are cached and mixing is linear.

## Telephone reality check

At 8 kHz G.711, music under speech costs intelligibility much faster than it does on speakers. That shapes three choices:

- Defaults lean safe: a deep duck and a low bed.
- The Timeline gets a "Hear as phone" toggle that plays the `ulaw` export instead of the 24 kHz preview.
- Loudness normalisation runs on the final mix, not the voice alone, so adding music doesn't make the voice quieter.

## Phases

1. **Mix works:** the music library (upload, list, delete, licence note), `MusicSettings` in the Audio settings modal, `Render` with the envelope duck, and all exports and share links on `Render`. Tests for the envelope and the mix.
2. **See it:** the Music lane on the Timeline, with the envelope drawn, intro and outro handles, presets, and "Hear as phone".
3. **Later:** music on and off per section, more than one track (a different bed per section), on-hold loops (music with a message repeated every N seconds), and a few royalty-free tracks shipped in the box.

## Open questions

- Will music be uploaded per customer, or kept as a shared licensed library, or both?
- Should a section be able to turn music off, for example to keep the voicemail prompt dry? (Planned for phase 3.)
- On-hold music is close to this but not the same. Should it be its own greeting type later?
