package pluralize

import (
	"regexp"
	"slices"
	"strings"
	"sync"
)

type singularRule struct {
	pattern     *regexp.Regexp
	replacement string
}

// railsUncountables matches the default uncountable words of Active Support.
var railsUncountables = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`(?i)\b(?:equipment|information|rice|money|species|series|fish|sheep|jeans|police)$`)
})

// railsSingularRules returns the default singular rules of Active Support in the order it tries them, which is the reverse of their definition. The rules are the same in Rails 7.2 and 8.1. They are compiled on first use, because most commands do not need them.
var railsSingularRules = sync.OnceValue(func() []singularRule {
	rules := [][2]string{
		// Irregular words. Active Support also has rules for their singular forms, which change nothing.
		{`(z)ombies$`, "${1}ombie"},
		{`(m)oves$`, "${1}ove"},
		{`(s)exes$`, "${1}ex"},
		{`(c)hildren$`, "${1}hild"},
		{`(m)en$`, "${1}an"},
		{`(p)eople$`, "${1}erson"},

		{`(database)s$`, "${1}"},
		{`(quiz)zes$`, "${1}"},
		{`(matr)ices$`, "${1}ix"},
		{`(vert|ind)ices$`, "${1}ex"},
		{`^(ox)en`, "${1}"},
		{`(alias|status)(es)?$`, "${1}"},
		{`(octop|vir)(us|i)$`, "${1}us"},
		{`^(a)x[ie]s$`, "${1}xis"},
		{`(cris|test)(is|es)$`, "${1}is"},
		{`(shoe)s$`, "${1}"},
		{`(o)es$`, "${1}"},
		{`(bus)(es)?$`, "${1}"},
		{`^(m|l)ice$`, "${1}ouse"},
		{`(x|ch|ss|sh)es$`, "${1}"},
		{`(m)ovies$`, "${1}ovie"},
		{`(s)eries$`, "${1}eries"},
		{`([^aeiouy]|qu)ies$`, "${1}y"},
		{`([lr])ves$`, "${1}f"},
		{`(tive)s$`, "${1}"},
		{`(hive)s$`, "${1}"},
		{`([^f])ves$`, "${1}fe"},
		{`(^analy)(sis|ses)$`, "${1}sis"},
		{`((a)naly|(b)a|(d)iagno|(p)arenthe|(p)rogno|(s)ynop|(t)he)(sis|ses)$`, "${1}sis"},
		{`([ti])a$`, "${1}um"},
		{`(n)ews$`, "${1}ews"},
		{`(ss)$`, "${1}"},
		{`s$`, ""},
	}
	compiled := make([]singularRule, len(rules))
	for i, rule := range rules {
		compiled[i] = singularRule{regexp.MustCompile("(?i)" + rule[0]), rule[1]}
	}
	return compiled
})

// SingularizeLikeRails returns the singular that Rails uses for names such as route helpers. Configured plurals take precedence over the default rules of Active Support. Unlike Singularize, it can return odd forms such as "canvase" for "canvases", so do not use it alone to look up files or tables. SingularCandidates combines both.
func (p *Pluralizer) SingularizeLikeRails(word string) string {
	if singular, ok := p.configured[strings.ToLower(word)]; ok {
		if strings.EqualFold(singular, word) {
			return word
		}
		return singular
	}
	if railsUncountables().MatchString(word) {
		return word
	}
	if prefix, last := splitLastWord(word); prefix != "" && last != "" {
		singular := p.configured[strings.ToLower(last)]
		if singular != "" && p.irregulars[singular] != singular {
			if strings.EqualFold(singular, last) {
				return word
			}
			return prefix + singular
		}
	}
	for _, rule := range railsSingularRules() {
		if rule.pattern.MatchString(word) {
			return rule.pattern.ReplaceAllString(word, rule.replacement)
		}
	}
	return word
}

// SingularCandidates returns the possible singular forms of word for looking up files, the preferred one first: the result of Singularize, then the one of Rails if it differs. A compound name with an irregular last word is itself the last candidate, because a model can have a plural name such as UserData. The result can contain word itself.
func (p *Pluralizer) SingularCandidates(word string) []string {
	lower := strings.ToLower(word)
	var candidates []string
	for _, singular := range []string{p.Singularize(lower), p.SingularizeLikeRails(lower)} {
		if singular != "" && !slices.Contains(candidates, singular) {
			candidates = append(candidates, singular)
		}
	}
	if _, _, _, ok := p.compound(lower); ok && !slices.Contains(candidates, lower) {
		candidates = append(candidates, lower)
	}
	return candidates
}
