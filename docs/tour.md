# Tour

A walk through the portal's main screens. The customers, greetings and recordings are made-up demo data (see [Regenerating these screenshots](#regenerating-these-screenshots)). The [README](../README.md) explains each feature in full.

## Greetings

Every greeting across customers, with its tags, voice and how much of it is recorded.

![The greetings list](screenshots/greetings.png)

## Customers and projects

A customer page brings together the customer's projects, greetings, change requests and share links. Its details (hours, phone, website…) fill the `{{variables}}` in their scripts.

![A customer page](screenshots/customer.png)

A project groups a customer's greetings, such as a main line or a holiday set.

![A project page](screenshots/project.png)

## The editor

The script is on the left. On the right, each block is shown with its recording, so you can play, regenerate or switch takes one sentence at a time.

![The greeting editor](screenshots/editor.png)

### Variables

`{{name}}` in a script is filled from the greeting's variables. Pronunciations also apply to the values variables bring in, and the dialog shows how the voice reads any value a pronunciation changes.

![The Variables dialog](screenshots/variables.png)

### Timeline

The greeting as it exports: sections, every block with its waveform, pauses and gaps, and tracks under the voice. Here a music loop ducks under the speech.

![The timeline](screenshots/timeline.png)

### History

Every version of the script, with line and word diffs and changes to variables and settings.

![A greeting's history](screenshots/history.png)

## Writing with AI

The new-project wizard drafts a set of greetings from the customer's details.

![The new-project wizard](screenshots/wizard.png)

In the editor, **Draft with AI** revises the script, writes new options, or fixes it for speech. The script keeps its `{{variables}}`. When a variable's value would be read badly, such as a phone number, website or hours, the writer proposes a pronunciation for that value instead. Tick the ones to keep and choose which list they go in.

![Fix for speech proposing pronunciations for variable values](screenshots/draft-with-ai.png)

## Speech rules

Writing rules the AI writer follows, and pronunciations swapped in just before text is sent to a voice. Shared entries apply everywhere. Customers, projects and greetings can add their own.

![The Speech rules page](screenshots/speech-rules.png)

## Audio library

Hold music, jingles and effects kept once, with licence details and where each item is used.

![The audio library](screenshots/library.png)

## Sharing with customers

A share link lets the customer read each script with its variables filled in, listen to it, and request changes, with no account needed.

![A customer's share link](screenshots/share.png)

Their requests arrive on the **Requests** page with any details they suggested, ready to apply, reply to, or start work on.

![A change request](screenshots/requests.png)

## Regenerating these screenshots

The screenshots come from a throwaway copy of the portal filled with demo data. Don't point these scripts at a portal with real data: they add customers, providers and rules.

1. Run an empty portal (a fresh database) with an admin account, as in [Development](../README.md#development). To capture the AI-drafted screen, add a working AI writer under **Providers**.
2. Fill it with demo data. This needs macOS (`say` records the voices) and ffmpeg:

   ```bash
   API=http://localhost:8080 EMAIL=admin@example.test PASSWORD=... python3 scripts/screenshots/seed.py
   ```

3. Capture the screenshots into `docs/screenshots/`. This needs [Playwright](https://playwright.dev) with Chromium. Set `PLAYWRIGHT` to its module path if Node can't find it. Pass screenshot names to retake only those, for example `wizard share`:

   ```bash
   WEB=http://localhost:5173 EMAIL=admin@example.test PASSWORD=... node scripts/screenshots/capture.js
   ```

Both scripts keep their working files (generated audio and the ids of what they made) in `.screenshots-work/`, or wherever `WORK` points. The wizard screenshot shows the AI writer's label and model, so give it a generic label first.
