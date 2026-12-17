package script

import (
	"regexp"
	"sort"
	"strings"
)

// Rule says a word or phrase the way a voice should say it.
type Rule struct {
	Word      string
	SayAs     string
	MatchCase bool
}

// Pronouncer rewrites the words its rules name, as whole words, in one pass:
// longer phrases win over words inside them, and replacements are not rewritten again.
type Pronouncer struct {
	re    *regexp.Regexp
	rules []Rule
}

// NewPronouncer builds a Pronouncer. Earlier rules win when two name the same word.
func NewPronouncer(rules []Rule) *Pronouncer {
	seen := map[string]bool{}
	var keep []Rule
	for _, r := range rules {
		r.Word = strings.TrimSpace(r.Word)
		key := strings.ToLower(r.Word)
		if r.Word == "" || seen[key] {
			continue
		}
		seen[key] = true
		keep = append(keep, r)
	}
	if len(keep) == 0 {
		return &Pronouncer{}
	}
	sort.SliceStable(keep, func(i, j int) bool { return len(keep[i].Word) > len(keep[j].Word) })
	parts := make([]string, len(keep))
	for i, r := range keep {
		pat := regexp.QuoteMeta(r.Word)
		// Only demand a word boundary where the word itself starts or ends with a letter or digit,
		// so entries like "C++" or "#" still match.
		if isWordByte(r.Word[0]) {
			pat = `\b` + pat
		}
		if isWordByte(r.Word[len(r.Word)-1]) {
			pat += `\b`
		}
		if !r.MatchCase {
			pat = "(?i:" + pat + ")"
		}
		parts[i] = "(" + pat + ")"
	}
	return &Pronouncer{re: regexp.MustCompile(strings.Join(parts, "|")), rules: keep}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// Apply returns text with every rule's word replaced by how it should be said.
func (p *Pronouncer) Apply(text string) string {
	if p == nil || p.re == nil {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range p.re.FindAllStringSubmatchIndex(text, -1) {
		for g := range p.rules {
			if m[2+2*g] >= 0 {
				b.WriteString(text[last:m[0]])
				b.WriteString(p.rules[g].SayAs)
				last = m[1]
				break
			}
		}
	}
	b.WriteString(text[last:])
	return b.String()
}
