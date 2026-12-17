package suggest

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"recording-manager/internal/llm"
	"recording-manager/internal/models"
	"recording-manager/internal/script"
)

// Splitting an import: an imported script (often one subtitle line per block) is
// shown to the model as numbered lines, and it proposes how to group them into
// greetings, sections and blocks, and which literal text to turn into variables.
// Lines are never reordered or rewritten, so recordings cut per line stay matched.

// Line is one block of an imported script, in order.
type Line struct {
	Text    string `json:"text"`
	PauseMs int    `json:"pause_ms,omitempty"` // set for pause blocks
	Section string `json:"section,omitempty"`  // title of the section this line opened, if any
	block   script.Block
	speech  int // index among speech lines; -1 for pauses
}

// Lines flattens a script into its blocks.
func Lines(src string) []Line {
	var out []Line
	speech := 0
	for _, sec := range script.Parse(src) {
		for i, b := range sec.Blocks {
			l := Line{Text: b.Text, block: b, speech: -1}
			if i == 0 {
				l.Section = sec.Title
			}
			if b.Kind == script.KindPause {
				l.Text, l.PauseMs = "", b.PauseMs
			} else if b.Kind == script.KindClip {
				l.Text = "" // a kept file: no speech to match audio against
			} else {
				l.speech = speech
				speech++
			}
			out = append(out, l)
		}
	}
	return out
}

// Plan is a proposed split of an import's lines into greetings.
type Plan struct {
	// LineCount is how many lines the plan was made for, so a stale plan is caught.
	LineCount int            `json:"line_count"`
	Greetings []PlanGreeting `json:"greetings"`
}

type PlanGreeting struct {
	Name        string         `json:"name"`
	Type        string         `json:"type"`  // a greeting type id, or "other"
	Start       int            `json:"start"` // first line; a greeting runs to the next one's start
	Sections    []PlanSection  `json:"sections"`
	BlockStarts []int          `json:"block_starts"` // lines that begin a block
	Variables   []PlanVariable `json:"variables"`
	Notes       string         `json:"notes"`
	Include     bool           `json:"include"`
}

type PlanSection struct {
	Title string `json:"title"`
	Start int    `json:"start"`
}

type PlanVariable struct {
	Name  string `json:"name"`
	Value string `json:"value"` // the exact text in the lines it replaces
}

var varNameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Normalize makes a plan consistent with its lines: greetings cover every line in
// order, each starts with a section and a block, and pauses are blocks of their own.
func (p *Plan) Normalize(lines []Line, fromModel bool) {
	n := len(lines)
	p.LineCount = n
	var gs []PlanGreeting
	for _, g := range p.Greetings {
		if g.Start >= 0 && g.Start < n {
			gs = append(gs, g)
		}
	}
	sort.SliceStable(gs, func(i, j int) bool { return gs[i].Start < gs[j].Start })
	var uniq []PlanGreeting
	for _, g := range gs {
		if len(uniq) == 0 || uniq[len(uniq)-1].Start != g.Start {
			uniq = append(uniq, g)
		}
	}
	if n == 0 {
		p.Greetings = []PlanGreeting{}
		return
	}
	if len(uniq) == 0 {
		uniq = []PlanGreeting{{Name: "Imported greeting"}}
	}
	uniq[0].Start = 0

	for gi := range uniq {
		g := &uniq[gi]
		end := n
		if gi+1 < len(uniq) {
			end = uniq[gi+1].Start
		}
		g.Name = strings.TrimSpace(g.Name)
		if g.Name == "" {
			g.Name = fmt.Sprintf("Greeting %d", gi+1)
		}
		g.Type = strings.TrimSpace(g.Type)
		if fromModel {
			g.Include = true
		}

		var secs []PlanSection
		for _, s := range g.Sections {
			if s.Start >= g.Start && s.Start < end && (len(secs) == 0 || secs[len(secs)-1].Start != s.Start) {
				s.Title = strings.TrimSpace(s.Title)
				secs = append(secs, s)
			}
		}
		sort.SliceStable(secs, func(i, j int) bool { return secs[i].Start < secs[j].Start })
		if len(secs) == 0 {
			secs = []PlanSection{{Title: lines[g.Start].Section, Start: g.Start}}
		}
		secs[0].Start = g.Start // a section the model put a line late still opens the greeting
		g.Sections = secs

		starts := map[int]bool{g.Start: true}
		for _, b := range g.BlockStarts {
			if b >= g.Start && b < end {
				starts[b] = true
			}
		}
		for _, s := range secs {
			starts[s.Start] = true
		}
		for i := g.Start; i < end; i++ {
			if lines[i].speech < 0 {
				starts[i] = true
				if i+1 < end {
					starts[i+1] = true
				}
			}
		}
		g.BlockStarts = g.BlockStarts[:0]
		for b := range starts {
			g.BlockStarts = append(g.BlockStarts, b)
		}
		sort.Ints(g.BlockStarts)

		seen := map[string]bool{}
		var vars []PlanVariable
		for _, v := range g.Variables {
			v.Name, v.Value = strings.TrimSpace(strings.Trim(v.Name, "{} ")), strings.TrimSpace(v.Value)
			if v.Value != "" && varNameRe.MatchString(v.Name) && !seen[v.Name] {
				seen[v.Name] = true
				vars = append(vars, v)
			}
		}
		if vars == nil {
			vars = []PlanVariable{}
		}
		g.Variables = vars
	}
	p.Greetings = uniq
}

// Part is one greeting built from a plan.
type Part struct {
	Name      string
	Type      string
	Script    string
	Variables map[string]string
	// Sources lists, for each speech block of Script in order, the speech lines it was
	// made from, so recordings cut per line can be joined to match.
	Sources [][]int
}

// Apply builds the included greetings of a normalized plan.
func (p Plan) Apply(lines []Line) []Part {
	var parts []Part
	for gi, g := range p.Greetings {
		end := len(lines)
		if gi+1 < len(p.Greetings) {
			end = p.Greetings[gi+1].Start
		}
		if !g.Include || g.Start >= end {
			continue
		}
		sub := newSubstituter(g.Variables)
		part := Part{Name: g.Name, Type: g.Type, Variables: map[string]string{}}
		var sections []script.Section
		for si, s := range g.Sections {
			sEnd := end
			if si+1 < len(g.Sections) {
				sEnd = g.Sections[si+1].Start
			}
			sec := script.Section{Title: s.Title}
			for bi, b := range g.BlockStarts {
				if b < s.Start || b >= sEnd {
					continue
				}
				bEnd := sEnd
				if bi+1 < len(g.BlockStarts) && g.BlockStarts[bi+1] < sEnd {
					bEnd = g.BlockStarts[bi+1]
				}
				if lines[b].speech < 0 {
					sec.Blocks = append(sec.Blocks, lines[b].block)
					continue
				}
				blk := lines[b].block
				var texts []string
				var src []int
				for i := b; i < bEnd; i++ {
					texts = append(texts, strings.TrimSpace(lines[i].block.Text))
					src = append(src, lines[i].speech)
				}
				blk.Text = sub.apply(strings.Join(texts, " "), part.Variables)
				sec.Blocks = append(sec.Blocks, blk)
				part.Sources = append(part.Sources, src)
			}
			if len(sec.Blocks) > 0 {
				sections = append(sections, sec)
			}
		}
		part.Script = script.Serialize(sections)
		parts = append(parts, part)
	}
	return parts
}

// substituter swaps literal values for {{variables}} in one pass, longest value first.
type substituter struct {
	re   *regexp.Regexp
	name map[string]string // value -> variable name
}

func newSubstituter(vars []PlanVariable) substituter {
	s := substituter{name: map[string]string{}}
	var vals []string
	for _, v := range vars {
		if _, dup := s.name[v.Value]; !dup {
			s.name[v.Value] = v.Name
			vals = append(vals, v.Value)
		}
	}
	if len(vals) == 0 {
		return s
	}
	sort.SliceStable(vals, func(i, j int) bool { return len(vals[i]) > len(vals[j]) })
	for i, v := range vals {
		vals[i] = regexp.QuoteMeta(v)
	}
	s.re = regexp.MustCompile(strings.Join(vals, "|"))
	return s
}

// apply returns text with values replaced and records each variable it used in used.
func (s substituter) apply(text string, used map[string]string) string {
	if s.re == nil {
		return text
	}
	return s.re.ReplaceAllStringFunc(text, func(m string) string {
		name := s.name[m]
		used[name] = m
		return "{{" + name + "}}"
	})
}

// SplitHints is what the model knows about who the import is for.
type SplitHints struct {
	CompanyName  string
	Profile      models.Profile
	Instructions string
}

const splitSystem = `You organise phone-system audio imported from another studio into greetings.

You get the script as numbered lines, in order. Lines often come from subtitles, so one sentence may be split over several lines, and one file may hold several separate greetings (for example a main greeting, an after-hours message, a holiday closure, voicemail and on-hold messages) one after another.

Propose:
- greetings: where each separate greeting starts. Split only where the content clearly changes purpose; if it is all one greeting, return one. Give each a short, plain name (for example "Main greeting", "After hours", "Christmas closure") and its type id from the list, or "other".
- sections: within a greeting, where a part starts that someone might re-record on its own (for example "Welcome", "Menu", "Closing"), with a short title. A short greeting can be a single untitled section.
- block_starts: the lines that begin a block. A block is one or two sentences: start a new block at a sentence boundary, and join lines that continue the same sentence.
- variables: text in that greeting's lines that should become a variable, so it can change later without re-recording the script: the company name ({{company}}), phone ({{phone}}), email ({{email}}), website ({{website}}), address ({{address}}), business hours ({{business_hours}}), holiday name ({{holiday_name}}), reopening date ({{reopen_date}}), or another short snake_case name. Give the value exactly as it appears in the lines, character for character, or it cannot be found. Leave out anything you are unsure of.
- notes: one line on anything the user should check, or an empty string.

Never reorder, drop or rewrite lines: you only say where things start. Every number you give must be a line number shown.`

var splitSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "greetings": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "name": {"type": "string"},
          "type": {"type": "string"},
          "start": {"type": "integer", "description": "Line number the greeting starts at."},
          "sections": {
            "type": "array",
            "items": {
              "type": "object",
              "properties": {"title": {"type": "string"}, "start": {"type": "integer"}},
              "required": ["title", "start"],
              "additionalProperties": false
            }
          },
          "block_starts": {"type": "array", "items": {"type": "integer"}},
          "variables": {
            "type": "array",
            "items": {
              "type": "object",
              "properties": {"name": {"type": "string"}, "value": {"type": "string"}},
              "required": ["name", "value"],
              "additionalProperties": false
            }
          },
          "notes": {"type": "string"}
        },
        "required": ["name", "type", "start", "sections", "block_starts", "variables", "notes"],
        "additionalProperties": false
      }
    }
  },
  "required": ["greetings"],
  "additionalProperties": false
}`)

// Split asks the model how to split lines into greetings and returns a normalized plan.
func Split(ctx context.Context, a llm.Adapter, lines []Line, h SplitHints, onEvent func(llm.Event)) (Plan, error) {
	var p strings.Builder
	if h.CompanyName != "" {
		p.WriteString("The recordings are for this company; its details may appear in the lines:\n<company>\n")
		field := func(k, v string) {
			if v = strings.TrimSpace(v); v != "" {
				fmt.Fprintf(&p, "%s: %s\n", k, v)
			}
		}
		field("Name", h.CompanyName)
		field("Phone", h.Profile.Phone)
		field("Email", h.Profile.Email)
		field("Website", h.Profile.Website)
		field("Address", h.Profile.Address)
		field("Business hours", h.Profile.BusinessHours)
		p.WriteString("</company>\n\n")
	}
	p.WriteString("Greeting type ids:\n")
	for _, t := range Types {
		fmt.Fprintf(&p, "- %s: %s\n", t.ID, t.Label)
	}
	p.WriteString("- other: anything else\n\nLines:\n")
	for i, l := range lines {
		switch {
		case l.block.Kind == script.KindClip:
			fmt.Fprintf(&p, "[%d] (sound clip: %s)\n", i, l.block.Text)
		case l.speech < 0:
			fmt.Fprintf(&p, "[%d] (pause %s)\n", i, script.FormatDuration(l.PauseMs))
		case l.Section != "":
			fmt.Fprintf(&p, "[%d] (was under the heading %q) %s\n", i, l.Section, l.Text)
		default:
			fmt.Fprintf(&p, "[%d] %s\n", i, l.Text)
		}
	}
	if h.Instructions != "" {
		fmt.Fprintf(&p, "\nExtra instructions from the user:\n%s\n", h.Instructions)
	}

	raw, err := a.GenerateJSON(ctx, llm.Request{System: splitSystem, Prompt: p.String(), Schema: splitSchema, OnEvent: onEvent})
	if err != nil {
		return Plan{}, err
	}
	var plan Plan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return Plan{}, fmt.Errorf("could not read the model's reply: %w", err)
	}
	plan.Normalize(lines, true)
	return plan, nil
}
