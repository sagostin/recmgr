// Package suggest drafts greeting scripts from a customer profile using an LLM.
package suggest

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"recording-manager/internal/llm"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

type GreetingType struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

var Types = []GreetingType{
	{"day", "Business hours", "Main greeting while the office is open, usually leading into the menu."},
	{"after_hours", "After hours", "Played when closed: states hours, offers voicemail or emergency options."},
	{"holiday", "Holiday closure", "Closed for a public holiday; when the office reopens."},
	{"lunch", "Lunch / short break", "Team briefly unavailable; call back or hold."},
	{"ivr_menu", "Menu (IVR)", "Department options with key presses."},
	{"hold", "On-hold message", "Messages played while callers wait in a queue."},
	{"voicemail", "Voicemail", "Prompt to leave a message."},
	{"emergency", "Emergency / unexpected closure", "Weather, power or other unplanned closure."},
}

func TypeLabel(id string) string {
	for _, t := range Types {
		if t.ID == id {
			return t.Label
		}
	}
	return id
}

type Input struct {
	CompanyName  string         `json:"company_name"`
	Profile      models.Profile `json:"profile"`
	Types        []string       `json:"types"`
	HolidayName  string         `json:"holiday_name"`
	Variants     int            `json:"variants"`
	Instructions string         `json:"instructions"`
	// For redrafting a single existing script.
	CurrentScript string `json:"current_script"`
	// FixForSpeech revises CurrentScript only where needed for a voice to read it well.
	FixForSpeech bool `json:"fix_for_speech"`
	// TTSProvider is the voice provider the script is for; it picks which writing rules apply.
	TTSProvider string `json:"tts_provider"`
	// Variables are the values the script's {{variables}} are filled with. They win over
	// the values the company profile supplies. The server adds a greeting's saved values.
	Variables map[string]string `json:"variables"`

	// Filled in by the server, not the client.
	WritingRules   []string      `json:"-"` // instructions for the voice that will read the script
	Pronunciations []script.Rule `json:"-"` // words re-spelled automatically before the voice reads them
}

type Suggestion struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Script string `json:"script"`
	Notes  string `json:"notes"`
}

// VariableFix is a pronunciation the AI writer proposes so a variable's value is read
// properly while the script keeps {{name}}: Word is the text in the value, SayAs how to say it.
type VariableFix struct {
	Variable string `json:"variable"`
	Value    string `json:"value"`
	Word     string `json:"word"`
	SayAs    string `json:"say_as"`
}

// Result is what one drafting call returns.
type Result struct {
	Suggestions    []Suggestion  `json:"suggestions"`
	Pronunciations []VariableFix `json:"pronunciations"`
}

const system = `You write scripts for business phone-system greetings (auto attendant, IVR, voicemail and on-hold), which an AI text-to-speech voice reads aloud.

Write every script in this markup:
- "# Title" on its own line starts a section. Use sections to split a greeting into parts that may be re-recorded on their own (for example "Welcome", "Menu", "Closing").
- A blank line separates blocks. Keep each block to one or two sentences: a block is the unit that gets regenerated.
- [pause 1s] or [pause 500ms] inserts silence. Use short pauses between menu options and before key information.
- {{name}} is a variable filled in later. Use {{holiday_name}} and {{reopen_date}} in holiday greetings unless the details are given. Do not invent facts.

Variables:
- The company's name, phone, email, website, address and business hours are variables. Never write those values out: always write {{company}}, {{phone}}, {{email}}, {{website}}, {{address}} or {{business_hours}}, so they can be changed later without rewriting the script. The same goes for every other variable listed under <variables>. Their current values are listed only so you know what they say.
- Phrase the sentence around a variable so it reads naturally whatever its value, for example "Our office hours are {{business_hours}}."
- The voice reads a variable's value exactly as written, after the pronunciation list is applied to it. Where a value would still be read badly under the writing rules (a phone number, website, email, abbreviation, time or unusual name written for the eye), do not write the value into the script. Instead return a pronunciation for it in "pronunciations": "word" is the exact text from the value (the shortest part that needs fixing, or the whole value), "say_as" is how the voice should say it, following the writing rules. These are applied automatically wherever the value is spoken. Return none for values that already read well or that the pronunciation list already fixes.

Write for the ear:
- Short, plain sentences in the requested tone. No emoji, markdown, bullets or symbols such as & or %.
- Any phone number that is not a variable: write it digit by digit with commas (for example "five five five, one two three, four five six seven").
- Any website address that is not a variable: spell it out the way it is spoken ("acme dot com").
- Put the action after the option: "For sales, press 1."
- A main greeting should run under about 30 seconds.
- Use only details from the company profile. Where any other detail you need is missing, use a new {{variable}}.`

var schema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "greetings": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "type":   {"type": "string", "description": "One of the requested greeting type ids."},
          "title":  {"type": "string", "description": "Short name for this draft."},
          "script": {"type": "string", "description": "The greeting in the markup."},
          "notes":  {"type": "string", "description": "One line on anything the user should check or fill in."}
        },
        "required": ["type", "title", "script", "notes"],
        "additionalProperties": false
      }
    },
    "pronunciations": {
      "type": "array",
      "description": "Fixes for variable values the voice would read badly. Empty when none are needed.",
      "items": {
        "type": "object",
        "properties": {
          "variable": {"type": "string", "description": "The variable's name, without braces."},
          "word":     {"type": "string", "description": "The exact text in the variable's value to replace."},
          "say_as":   {"type": "string", "description": "How the voice should say it."}
        },
        "required": ["variable", "word", "say_as"],
        "additionalProperties": false
      }
    }
  },
  "required": ["greetings", "pronunciations"],
  "additionalProperties": false
}`)

// Values returns what each {{variable}} is filled with: the company profile's values,
// then the given variables over them. Empty values are left out.
func (in Input) Values() map[string]string {
	pr := in.Profile
	out := map[string]string{}
	for k, v := range map[string]string{
		"company": in.CompanyName, "phone": pr.Phone, "email": pr.Email, "website": pr.Website,
		"address": pr.Address, "business_hours": pr.BusinessHours, "holiday_name": in.HolidayName,
	} {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	for k, v := range in.Variables {
		if k, v = strings.TrimSpace(k), strings.TrimSpace(v); k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

// Generate drafts greetings. onEvent, if not nil, receives the model's output as it streams.
func Generate(ctx context.Context, a llm.Adapter, in Input, onEvent func(llm.Event)) (Result, error) {
	if len(in.Types) == 0 {
		return Result{}, fmt.Errorf("pick at least one greeting type")
	}
	if in.FixForSpeech && strings.TrimSpace(in.CurrentScript) == "" {
		return Result{}, fmt.Errorf("there is no script to fix")
	}
	values := in.Values()
	pron := script.NewPronouncer(in.Pronunciations)
	variants := min(max(in.Variants, 1), 3)
	if in.FixForSpeech {
		variants = 1
	}

	var p strings.Builder
	p.WriteString("<company>\n")
	field := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			fmt.Fprintf(&p, "%s: %s\n", k, v)
		}
	}
	pr := in.Profile
	field("Name {{company}}", in.CompanyName)
	field("Industry", pr.Industry)
	field("Phone {{phone}}", pr.Phone)
	field("Email {{email}}", pr.Email)
	field("Website {{website}}", pr.Website)
	field("Address {{address}}", pr.Address)
	field("Time zone", pr.Timezone)
	field("Business hours {{business_hours}}", pr.BusinessHours)
	field("Departments / menu options", pr.Departments)
	field("Notes", pr.Notes)
	p.WriteString("</company>\n\n")

	if len(values) > 0 {
		p.WriteString("<variables>\nWrite these as {{name}} in the script. Each is spoken as its value:\n")
		for _, k := range slices.Sorted(maps.Keys(values)) {
			v := values[k]
			fmt.Fprintf(&p, "{{%s}} = %q", k, v)
			if said := pron.Apply(v); said != v {
				fmt.Fprintf(&p, " (the pronunciation list already makes the voice say %q)", said)
			}
			p.WriteString("\n")
		}
		p.WriteString("</variables>\n\n")
	}

	tone := pr.Tone
	if tone == "" {
		tone = "warm and professional"
	}
	lang := pr.Language
	if lang == "" {
		lang = "English"
	}
	fmt.Fprintf(&p, "Tone: %s\nLanguage: %s\n\n", tone, lang)

	p.WriteString("Write these greetings:\n")
	for _, t := range in.Types {
		desc := t
		for _, gt := range Types {
			if gt.ID == t {
				desc = gt.Label + ": " + gt.Description
			}
		}
		fmt.Fprintf(&p, "- %s (type id %q)\n", desc, t)
	}
	if variants > 1 {
		fmt.Fprintf(&p, "\nWrite %d distinct variants of each, so the user can choose.\n", variants)
	}
	if in.HolidayName != "" {
		fmt.Fprintf(&p, "\nThe holiday is %s.\n", in.HolidayName)
	}
	if len(in.WritingRules) > 0 {
		p.WriteString("\nRules for the voice that will read this script. Follow them; where one conflicts with your general guidance, the rule wins:\n")
		for _, r := range in.WritingRules {
			fmt.Fprintf(&p, "- %s\n", strings.ReplaceAll(strings.TrimSpace(r), "\n", " "))
		}
	}
	if len(in.Pronunciations) > 0 {
		p.WriteString("\nThese words are re-spelled automatically just before the voice reads them. Write them normally, as shown on the left, and do not re-spell them yourself:\n")
		for _, r := range in.Pronunciations {
			fmt.Fprintf(&p, "- %s (read as %q)\n", r.Word, r.SayAs)
		}
	}
	switch {
	case in.FixForSpeech:
		fmt.Fprintf(&p, "\nThis is the current script:\n<current_script>\n%s\n</current_script>\n"+
			"Do not rewrite it. Change only what a voice would read badly, following the rules above: how websites, emails, "+
			"addresses, numbers, times, dates and abbreviations are written. Keep the wording, sections, blocks, pauses, "+
			"[tags] and {{variables}} exactly as they are otherwise. Fix variable values that would be read badly with "+
			"pronunciations, not in the script. Write one draft, and in its notes list what you changed, "+
			"or say nothing needed changing.\n", in.CurrentScript)
	case in.CurrentScript != "":
		fmt.Fprintf(&p, "\nThis is the current script. Revise it rather than starting over:\n<current_script>\n%s\n</current_script>\n", in.CurrentScript)
	}
	if in.Instructions != "" {
		fmt.Fprintf(&p, "\nExtra instructions from the user:\n%s\n", in.Instructions)
	}

	raw, err := a.GenerateJSON(ctx, llm.Request{System: system, Prompt: p.String(), Schema: schema, OnEvent: onEvent})
	if err != nil {
		return Result{}, err
	}
	var out struct {
		Greetings      []Suggestion  `json:"greetings"`
		Pronunciations []VariableFix `json:"pronunciations"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Result{}, fmt.Errorf("could not read the model's reply: %w", err)
	}
	// Normalise the markup so what the user sees is exactly what the editor will parse.
	for i := range out.Greetings {
		out.Greetings[i].Script = script.Serialize(script.Parse(out.Greetings[i].Script))
	}
	return Result{Suggestions: out.Greetings, Pronunciations: CleanFixes(out.Pronunciations, values, in.Pronunciations)}, nil
}

// CleanFixes keeps the proposed fixes that name text really in a variable's value and that
// the existing pronunciations don't already cover, one per word, and fills in each Value.
func CleanFixes(fixes []VariableFix, values map[string]string, existing []script.Rule) []VariableFix {
	pron := script.NewPronouncer(existing)
	seen := map[string]bool{}
	out := []VariableFix{}
	for _, f := range fixes {
		f.Variable = strings.Trim(strings.TrimSpace(f.Variable), "{} ")
		f.Word, f.SayAs = strings.TrimSpace(f.Word), strings.TrimSpace(f.SayAs)
		key := strings.ToLower(f.Word)
		val, ok := values[f.Variable]
		if !ok || f.Word == "" || f.SayAs == "" || strings.EqualFold(f.Word, f.SayAs) || seen[key] ||
			!strings.Contains(strings.ToLower(val), key) || pron.Apply(f.Word) != f.Word {
			continue
		}
		seen[key] = true
		f.Value = val
		out = append(out, f)
	}
	return out
}
