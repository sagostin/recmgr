# Recording Manager

A portal for writing, generating and managing customer phone greetings (auto attendant, IVR, after-hours, holiday, on-hold, voicemail) with AI text-to-speech.

- **Block-based scripts.** A greeting is plain-text markup split into sections and blocks. Each block is recorded on its own, so you can regenerate one sentence, one section, or the whole greeting.
- **Take history.** Every regeneration is kept. Play earlier takes and switch back to any of them.
- **Stale tracking.** Edit a block's text, voice, speed or a variable, and only that block is marked out of date.
- **Many providers.** OpenAI (and any OpenAI-compatible TTS server), ElevenLabs, Deepgram Aura, Google Cloud, Azure Speech, a bundled offline voice (espeak-ng) and a test tone. Mix voices per block.
- **AI-drafted scripts.** Enter a company's details (hours, departments, phone, tone…) and get day, after-hours, holiday and other greetings drafted. Works with Claude (Anthropic) or any OpenAI-compatible chat endpoint: OpenAI, Azure OpenAI, OpenRouter, Groq, Ollama, LM Studio, vLLM.
- **Telephony exports.** WAV 8 kHz PCM, µ-law, A-law, 16 kHz, 24 kHz and MP3, with optional loudness normalisation and silence trimming.
- **Timeline and music.** See the greeting as it exports, move and cut blocks, lay music or effects under the voice with automatic ducking, and split the result into separate files.
- **Audio library.** Hold music, jingles and effects kept once, with licence details, for use in any greeting.
- **Speech rules.** Writing rules the AI follows and pronunciations swapped in before audio is made, shared or per customer, project or greeting.
- **Customer sharing.** Expiring links where customers listen, request changes and approve new versions, with no account needed.

![The greeting editor: the script on the left, each block with its recording on the right](docs/screenshots/editor.png)

More screens are in the [tour](docs/tour.md).

Stack: Go (net/http, GORM, Postgres) · Vite + React + TypeScript · ffmpeg · Docker Compose.

## Run it

```bash
cp .env.example .env    # optional: add provider keys
docker compose up -d --build
```

Open http://localhost:8088. The bundled **Local voice** and **Test tone** providers work with no keys, so you can try the whole flow straight away.

Keys in `.env` create providers the first time the API starts. After that, add, edit and remove providers (and their endpoints, models and keys) on the **Providers** page.

Open the portal and create the first admin account (or set `ADMIN_EMAIL` / `ADMIN_PASSWORD` to create it at startup). Admins add teammates on the **Users** page.

## Users and roles

| Role | Can |
| --- | --- |
| Viewer | Browse customers and greetings, listen, export audio |
| Editor | Everything a viewer can, plus write scripts, generate audio, manage customers and greetings |
| Admin | Everything, plus manage users and providers |

Sign-in uses an HttpOnly session cookie (30 days, extended while in use). Every customer is visible to every user. If two people edit the same script, the second save is stopped and they choose whether to load the other version or keep their own. Greetings and takes show who last edited or recorded them.

Serve the portal over HTTPS in production (put it behind your TLS proxy): cookies are marked Secure when the proxy sends `X-Forwarded-Proto: https`.

## Projects, copying and import

- **Projects** group a customer's greetings, for example "Main line" or "Holiday 2027". The new-project wizard files its drafts into one. Moving a project to another customer takes its greetings along.
- **Copy or move** greetings from any list by ticking them, or from the editor's More actions. Copies can take the recordings with them. When copying to another customer, `{{company}}`, `{{phone}}`, `{{website}}`, `{{email}}`, `{{address}}` and `{{business_hours}}` are refilled from the new customer, and the blocks that change are marked out of date.
- **Clone project** copies a whole project, optionally for another customer.
- **Import → ElevenLabs Studio** reads projects over the API, using an ElevenLabs provider's key. Each chapter becomes a greeting and each paragraph becomes a block, with its voice kept. ElevenLabs only serves audio per chapter, so the latest render is kept with the greeting as a file.
- **Import → Murf or exported files**: Murf has no Studio API. Export **Voice only** (one WAV or MP3) and **Script as SRT** (single file) and upload both. The audio is cut at each subtitle line, so every Murf block becomes a block here with its own recording. The importer also accepts a script (TXT or DOCX, or pasted) with one audio file per block, audio files on their own, or a zip of any of these.
- **Kept audio**: any greeting can store audio files as they are, such as imported renders or reference recordings, and play or download them.
- **Murf** is also available as a voice provider (Falcon voices), so Murf scripts can be re-recorded block by block here.
- **Split into separate greetings with AI**: when an import holds several greetings (for example day, night and holiday in one file), the AI proposes greeting names, sections, blocks and variables. You review and untick before importing. Lines are never reordered or rewritten, so each recording stays with its line.
- **Tags** label greetings (`day`, `after-hours`, `holiday`…). Lists can be filtered by tag.

![A project: its greetings, how much is recorded, change requests and share links](docs/screenshots/project.png)

## Writing with AI

The new-project wizard drafts a set of greetings from a customer's details. Inside the editor, **Draft with AI** can:

- **Revise current script** following your instructions.
- **Fix for speech**: keep the wording and fix only what a voice would read badly, such as websites, numbers and addresses.
- **Write new**: two fresh options to choose from.

While the model works, an activity panel shows what it is writing.

![The new-project wizard picking which greetings to draft](docs/screenshots/wizard.png)

**Variables stay variables.** The writer is given every `{{variable}}` with its current value (the greeting's own values, then the customer's details) and keeps `{{name}}` in the script. When a value would be read badly under the writing rules, such as a phone number, website, email or hours written for the eye, it proposes a pronunciation for that value instead of writing the value out. Proposals already covered by a pronunciation are left out. Tick the ones to keep, choose the list they go in (customer, project or greeting), and they're saved when you use the draft. The wizard saves them to the customer.

![Fix for speech proposing pronunciations for the phone, website and hours values](docs/screenshots/draft-with-ai.png)

## Voices and speech rules

**Hear voices** (next to any voice picker) plays the same line in each of a provider's voices so you can compare them, filter by gender, and mark favourites. A sample is made once with the provider, using its credits, then kept for everyone.

The **Speech rules** page helps the voices read scripts properly:

- **Writing rules** are followed by the AI writer when it drafts, revises or fixes a script for speech. A rule can apply to all voices or to chosen ones.
- **Pronunciations** swap a word or phrase for how it should be said, just before the text is sent to a voice. Shared entries apply everywhere. A customer, project or greeting can add its own, and for the same word the narrowest one wins. Changing an entry marks the audio it affects as out of date.
- Pronunciations apply after `{{variables}}` are filled in, so they also fix the values variables bring in. The **Variables** dialog shows how the voice reads any value a pronunciation changes.

![Speech rules: writing rules for the AI writer, then the shared pronunciation list](docs/screenshots/speech-rules.png)

![The Variables dialog showing how the voice reads a website value](docs/screenshots/variables.png)

## Audio library

The **Library** page keeps hold music, jingles and sound effects to use in any greeting. Each item records its source, licence, credit and links, and the list shows how many have no licence noted: on-hold and IVR music is commercial use, so keep this filled in. An item can be for everyone or for one customer. Adding it to a greeting gives the greeting its own copy, so later edits to the library don't change greetings that already use it.

![The audio library with licence details and where each item is used](docs/screenshots/library.png)

**Find music** opens a search on Pixabay or Freesound in a new tab. Download what you like and drop the files on the Library; the upload fills in that site's licence. These sites don't offer an import for business use (Pixabay has no audio API, and Freesound's API is free only for non-commercial use), so downloading stays a manual step.

## Timeline

The editor's **Timeline** tab shows the greeting exactly as it exports: every block where it lands, with silence trimming, gaps and pauses applied, a waveform for each recording, and a playhead that follows playback. Blocks with no recording yet are shown with an estimated length.

![The timeline: sections, voice blocks with waveforms, and a music track ducking under the voice](docs/screenshots/timeline.png)

Editors can also edit there:

- **Add audio clips:** drop audio files from your computer onto the track, or drag one of the greeting's kept files from the clip bin. The bin can also add items from the Library, delete a clip, or clear the ones not in use. A clip is written into the script as `[audio: File name.wav]`, so the script, history and share links stay the source of truth. Clips are never regenerated or silence-trimmed.
- **Move:** drag any block, clip or pause to a new place (or Alt+←/→). Its paragraph moves in the script and it keeps its recording.
- **Cut:** select a block and drag its edges to cut audio off the start or end. Nothing is lost; drag back or use *Undo cuts*. A new recording of the block starts uncut.
- **Duplicate** (⌘D) copies a block with its recording, so the copy plays straight away. **Split at playhead** (S) cuts an audio clip in two; split speech with `[break]` in the script instead.
- **Remove** (Delete) waits a few seconds so it can be undone with the recording intact. ⌘Z undoes the other timeline edits too.
- **Split into files:** see below.
- **History** lists the latest versions of the timeline, each with **Roll back**. See [History](#history).

### Tracks under the voice

Drop a kept clip (or an audio file) on the **Tracks** lane to play it under the voice, such as music or ambience. Each track has its own:

- volume, fades, loop and mute
- **ducking**: an intensity slider with Subtle, Standard, Strong and Under voice only presets, plus how quickly it dips and comes back. Optionally it also ducks under the tracks above it.

Drag a track to move it. It snaps to block starts and stays pinned to the block before it, so it keeps its place when the script changes. Drag its edges to trim it.

**Before / After the voice** adds time for music to play alone. The mix goes into playback, downloads, section audio, share links and review snapshots. Per-block exports stay voice only.

### Splitting into files

**Split into files** turns on click-to-split: click the timeline to cut the greeting there, across the voice and every track. Splits snap to block edges. Drag a split by its scissors to move it, or select it and press Delete to remove it. With no clip selected, S splits at the playhead.

- Each file stands on its own. Tracks fade out before a split and back in after it, using their own fades, and duck only under the voice in the same file. Playback, share links and single-file downloads include the same fades.
- A split is pinned to the block it sits in or leads up to, so it stays put when recordings change length.
- The **Files** lane shows each file's name and length. A file is named after the section it opens with.
- When a greeting has splits, **Export** starts on **At splits**: a zip with one file per part, music included, plus `index.csv`.

## Sharing with customers

Customers don't need an account. Share a **project** (its Share button), some **greetings** (tick them, then Share…, or Share with customer… in the editor) or **all of a customer's greetings** (Share on the customer page). This makes a link:

- The customer reads each script (variables filled in, studio tags hidden) and listens to the current recordings. Nothing can be edited from the link. When some blocks are out of date, the page says the recording may not match the text yet.
- Links expire (30 days by default, or 7, 14, 90 days or never). You can extend, reopen, turn off or delete a link, and see how often it was opened.
- **Only people with these emails** asks visitors for an address on the list (or a whole domain such as `@acme.com`) before showing anything. It isn't verified, so treat it as a light check rather than a login.
- With **Let them request changes** on, the customer can ask for a change to a greeting, point at the sentence they mean, and suggest new values for details such as hours or phone number. They see their requests and your replies on the same link.

![What the customer sees on a share link](docs/screenshots/share.png)

Requests appear on the **Requests** page (the sidebar shows how many are new) and on the customer and project pages. You can also log a request someone made by phone or email. On a request you can reply (the customer sees replies on their link), apply suggested details to the greeting (the blocks that use them become out of date), open the greeting to make the change, and mark it in progress, done or declined. A customer reply to a closed request opens it again.

![A customer's change request with suggested details and the conversation](docs/screenshots/requests.png)

### Making the change and getting it approved

On a request about a greeting, **Start work…** asks where to make the change:

- **Edit the greeting** itself. Its history keeps the old version.
- **Make a new version**: copy the greeting and change the copy, so the one in use stays as it is until it's approved.
- **Clone the whole project** and work in the copy, for a new season or a set of related changes.

Copies can take the recordings with them, so only changed blocks need recording again. The details the customer suggested can be applied straight away (for a clone, to every greeting that uses them). Copies remember the greeting or project they came from.

Starting work keeps a frozen copy of what the customer has now: its text, details and recording. When the change is ready, **Send for review** freezes the new version and makes a review link. For each changed greeting, the customer sees before and after players, changed details, and the script with added and removed words marked. For a cloned project, only the greetings that changed are shown. Edits after sending don't change what the review shows. The link also shows on the customer's share link.

The customer approves or asks for more changes, with a note. Approving closes the request and names the version "Approved by …" in each greeting's history. Asking for changes sends the request back to the team, with the note in its conversation. Sending a new review replaces one that is still waiting, and a review can be withdrawn.

Share links are stored with their scope (`greetings`, `project` or `customer`). The `customer` scope is the start of a fuller customer portal, which can build on the same links, requests and comments.

## History

Every greeting keeps its past versions, shown on its **History** tab:

- The editor saves as you type. Saves by the same person within 10 minutes of each other fold into one version, so the list stays readable. Edits that are undone leave no version behind.
- Each generation records a checkpoint of the script, voice and settings that were sent, and lists the blocks it recorded.
- Each version shows a line and word diff against the version before it or against the editor now. Changes to name, voice, speed, settings, variables and tags are listed as well.
- Timeline edits (moves, cuts, tracks, splits, removed blocks) each get their own version, so every step can be rolled back to. Repeating the same change, such as adjusting one track's volume, folds into one version.
- A version can be named, for example "Sent to client".
- **Restore timeline** brings back the script with its recordings, cuts, tracks, splits, gaps and the time around the voice. Recordings of removed blocks are kept for this. Audio files deleted from the greeting can't be brought back, so their tracks are left out.
- **Restore script only** brings back just the text. Versions from before timelines were kept offer only this. Either way a restore adds a new version, so it can be undone.

![A greeting's history with a word diff against the version before](docs/screenshots/history.png)

In the editor, a bar shows how the script has changed since the last recording. Out-of-date blocks show the words that changed since their recording.

## Script markup

```text
# Welcome
Thank you for calling {{company}}. [pause 500ms] Your call is important to us.

# Menu
[voice: nova] [speed: 0.95] For sales, press 1. [break] For support, press 2.

[pause 1s]

[style: calm, reassuring] For all other enquiries, please stay on the line.
```

| Markup | Meaning |
| --- | --- |
| `# Title` | Starts a section |
| blank line | Starts a new block |
| `[pause 1.5s]` `[pause 500ms]` `[pause]` | Silence (default 1s). Aliases: `wait`, `silence` |
| `[break]` | Splits a block mid-paragraph |
| `[voice: x]` `[provider: id]` `[speed: 0.9]` `[style: …]` | Per-block overrides for the rest of the paragraph |
| `{{name}}` | Variable, set per greeting |
| any other `[tag]` | Passed through to ElevenLabs (audio tags such as `[laughs]`); stripped for other providers |

You can edit in the script pane or directly on the blocks. Both stay in sync, and unchanged blocks keep their recordings.

## Development

```bash
# Postgres
docker compose up -d db   # or point DATABASE_URL at your own

# API on :8080 (needs ffmpeg; espeak-ng optional)
cd backend && go run ./cmd/server

# Web on :5173, proxying /api to :8080
cd frontend && npm install && npm run dev
```

Tests: `cd backend && go test ./...` · Type check: `cd frontend && npx tsc --noEmit`

Screenshots: the images in `docs/screenshots` come from demo data. To regenerate them, see [Regenerating these screenshots](docs/tour.md#regenerating-these-screenshots).

### Configuration

The API reads these environment variables. Provider keys are only read on first start, to create provider rows.

| Variable | Default |
| --- | --- |
| `ADDR` | `:8080` |
| `DATABASE_URL` | `postgres://recmgr:recmgr@localhost:5432/recmgr?sslmode=disable` |
| `WORKERS` | `3` (background generation jobs at once) |
| `ADMIN_EMAIL`, `ADMIN_PASSWORD` | unset: create the first admin on the sign-in screen |
| `FFMPEG_PATH`, `ESPEAK_PATH` | `ffmpeg`, `espeak-ng` |
| `OPENAI_API_KEY`, `OPENAI_BASE_URL`, `OPENAI_TTS_MODEL`, `OPENAI_CHAT_MODEL` | `https://api.openai.com/v1`, `gpt-4o-mini-tts`, `gpt-4.1-mini` |
| `ELEVENLABS_API_KEY`, `ELEVENLABS_MODEL` | `eleven_multilingual_v2` |
| `DEEPGRAM_API_KEY`, `GOOGLE_TTS_API_KEY` | |
| `AZURE_SPEECH_KEY`, `AZURE_SPEECH_REGION` | `eastus` |
| `ANTHROPIC_API_KEY`, `ANTHROPIC_MODEL` | `claude-opus-5-5` |

### Layout

```
backend/
  cmd/server          entrypoint
  internal/config     environment settings
  internal/db         connection and migrations
  internal/script     markup parser and serialiser, pronunciation rewriting
  internal/audio      PCM, trimming, assembly, track mixing and ducking, ffmpeg export
  internal/tts        TTS adapters
  internal/llm        LLM adapters (Anthropic SDK, OpenAI-compatible)
  internal/suggest    drafting prompts and AI import splitting
  internal/studio     ElevenLabs Studio client, uploaded-file handling
  internal/models     GORM models (schema via AutoMigrate)
  internal/store      data access, script/block reconciliation, history, sharing, library, job queue
  internal/worker     background generation (Postgres SKIP LOCKED queue)
  internal/api        REST API
frontend/src
  pages/GreetingEditor.tsx   script + blocks editor
  components/Timeline.tsx    timeline, clip bin, tracks and file splits
  pages/Wizard.tsx           new project / AI drafting
  pages/Import.tsx           imports
  pages/Library.tsx          audio library
  pages/Requests.tsx         customer requests and reviews
  pages/Share.tsx, Review.tsx  customer-facing share and review pages
  pages/Providers.tsx        endpoint management
docs/                 design notes, the tour, and screenshots/
scripts/screenshots/  demo-data seed and screenshot capture
```

### Notes

- Audio is stored in Postgres as 24 kHz mono PCM, so the `pgdata` volume is the only thing to back up.
- Provider API keys are stored in the database in plain text and never returned by the API. Protect the database accordingly.
- Adding a TTS provider: implement `tts.Adapter` (two methods) and add an entry to `tts.Types`. The UI picks it up automatically.

## License

Copyright © 2026 the Recording Manager authors.

This program is free software: you can redistribute it and/or modify it under the terms of the GNU Affero General Public License as published by the Free Software Foundation, either version 3 of the License, or (at your option) any later version. See [LICENSE](LICENSE).

If you run a modified version for other people to use over a network, the AGPL requires you to offer them that version's source code.

ffmpeg and espeak-ng are run as separate programs and keep their own licences.
