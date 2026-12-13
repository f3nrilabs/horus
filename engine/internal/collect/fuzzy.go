package collect

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Fuzzy matching for observed domains.
//
// The permutation set in BrandFilter.PermSet only holds single-edit variants
// of each keyword, so an observed domain that combines two tricks (an ASCII
// lookalike plus an extra word, a Turkish dotless ı, a hyphen inside the
// brand, a keyboard-neighbour typo, …) never matched. The functions here look
// at an observed label the way a person reading it would:
//
//   - skeleton folds characters that look alike (q→g, 1/i/ı→l, 0→o, rn→m,
//     cyrillic/greek lookalikes, Latin diacritics) to one canonical letter, so
//     "qaranti", "garantl", "garantı" and "a1o1" collapse onto the brand;
//   - hyphens are ignored when comparing ("ak-bank", "a-101");
//   - an edit distance on the plain characters catches keyboard-neighbour and other
//     single-character replacements ("garanty", "akbsnk") for keywords long
//     enough that a one-letter change is still distinctive;
//   - every hyphen-separated token, and every window of the de-hyphenated
//     label, is checked too, so the brand lookalike can sit next to bait words
//     ("qaranti-giris", "a1o1-kampanya").

// Additional permutation kinds produced by fuzzy matching. Persisted in the
// score breakdown like the other Kind* constants.
const (
	KindHyphenation = "hyphenation" // brand split by hyphens: ak-bank, a-101
	KindTypo        = "typo"        // one or two character replacements: garanty, akbsnk
	KindCombosquat  = "combosquat"  // lookalike of the brand plus other words: qaranti-giris
)

// minFuzzyKeyword is the shortest keyword fuzzy matching runs for. Shorter
// keywords collide with too many unrelated labels.
const minFuzzyKeyword = 3

// confusable maps single code points to the ASCII letter they are read as.
// Applied before the ASCII visual classes in skeletonRune.
var confusable = map[rune]rune{
	// Turkish and other Latin letters with diacritics.
	'ı': 'i', 'İ': 'i', 'ğ': 'g', 'ş': 's', 'ç': 'c', 'ö': 'o', 'ü': 'u',
	'â': 'a', 'î': 'i', 'û': 'u', 'á': 'a', 'à': 'a', 'ä': 'a', 'ã': 'a', 'å': 'a',
	'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e', 'í': 'i', 'ì': 'i', 'ï': 'i',
	'ó': 'o', 'ò': 'o', 'ô': 'o', 'õ': 'o', 'ø': 'o', 'ú': 'u', 'ù': 'u',
	'ñ': 'n', 'ý': 'y', 'ÿ': 'y', 'ć': 'c', 'č': 'c', 'ś': 's', 'š': 's',
	'ź': 'z', 'ż': 'z', 'ž': 'z', 'ł': 'l', 'ń': 'n', 'ę': 'e', 'ą': 'a',
	// Cyrillic.
	'а': 'a', 'в': 'b', 'с': 'c', 'ԁ': 'd', 'е': 'e', 'ё': 'e', 'һ': 'h', 'і': 'i',
	'ї': 'i', 'ј': 'j', 'к': 'k', 'ӏ': 'l', 'м': 'm', 'п': 'n', 'о': 'o', 'р': 'p',
	'ԛ': 'q', 'г': 'r', 'ѕ': 's', 'т': 't', 'ц': 'u', 'у': 'y', 'х': 'x', 'ԝ': 'w',
	// Greek.
	'α': 'a', 'β': 'b', 'ε': 'e', 'η': 'n', 'ι': 'i', 'κ': 'k', 'ν': 'v', 'ο': 'o',
	'ρ': 'p', 'τ': 't', 'υ': 'u', 'χ': 'x', 'ω': 'w', 'γ': 'y',
	// Latin letters without a canonical decomposition (IPA, small capitals,
	// stroked letters). Letters with diacritics that do decompose are handled
	// by foldDiacritic, so they need no entry here.
	'ɑ': 'a', 'ɐ': 'a', 'ə': 'e', 'ɛ': 'e', 'ɡ': 'g', 'ɢ': 'g', 'ǥ': 'g', 'ɩ': 'i',
	'ɪ': 'i', 'ʀ': 'r', 'ɼ': 'r', 'ɍ': 'r', 'ɾ': 'r', 'ɽ': 'r', 'ŋ': 'n', 'ɴ': 'n',
	'ƫ': 't', 'ŧ': 't', 'đ': 'd', 'ɗ': 'd', 'ħ': 'h', 'ƅ': 'b', 'ɓ': 'b', 'ƈ': 'c',
	'ɕ': 'c', 'ƙ': 'k', 'ɱ': 'm', 'ɲ': 'n', 'ɵ': 'o', 'ƥ': 'p', 'ʠ': 'q', 'ʂ': 's',
	'ʋ': 'v', 'ʍ': 'w', 'ƴ': 'y', 'ʏ': 'y', 'ƶ': 'z', 'ȥ': 'z', 'ʐ': 'z', 'ɫ': 'l',
	'ɬ': 'l', 'ɭ': 'l', 'ʟ': 'l', 'ɦ': 'h', 'ʜ': 'h', 'ɟ': 'j', 'ʝ': 'j',
}

// foldDiacritic returns the ASCII base letter of a letter with diacritics
// (á, ǎ, ţ, ṛ, ğ, …) using its canonical decomposition, or r unchanged when
// it has none.
func foldDiacritic(r rune) rune {
	if r < 0x80 {
		return r
	}
	for _, d := range norm.NFD.String(string(r)) {
		if d < 0x80 && unicode.IsLetter(d) {
			return unicode.ToLower(d)
		}
		break
	}
	return r
}

// skeletonRune folds one code point to its visual class.
func skeletonRune(r rune) rune {
	if c, ok := confusable[r]; ok {
		r = c
	} else {
		r = foldDiacritic(r)
	}
	switch r {
	case '1', 'i', 'l':
		return 'l'
	case '0':
		return 'o'
	case 'q':
		return 'g'
	case '5':
		return 's'
	case '3':
		return 'e'
	case '4':
		return 'a'
	case '7':
		return 't'
	case '8':
		return 'b'
	case 'v':
		return 'u'
	}
	return r
}

// skeleton returns the visual skeleton of a label: hyphens dropped, every code
// point folded with skeletonRune, and the two-letter lookalikes "rn", "vv",
// "cl" collapsed to the letter they imitate.
func skeleton(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(label) {
		if r == '-' {
			continue
		}
		b.WriteRune(skeletonRune(r))
	}
	s := b.String()
	// After folding, v→u, so "vv" became "uu".
	s = strings.ReplaceAll(s, "rn", "m")
	s = strings.ReplaceAll(s, "uu", "w")
	s = strings.ReplaceAll(s, "cl", "d")
	return s
}

// maxTypoDistance is the edit distance allowed between a label and a
// keyword for a typo match. Short keywords get no slack: a
// one-letter change of a four-letter brand is usually a different word.
func maxTypoDistance(keywordLen int) int {
	switch {
	case keywordLen >= 9:
		return 2
	case keywordLen >= 5:
		return 1
	default:
		return 0
	}
}

// editDistance is the optimal-string-alignment (restricted Damerau-
// Levenshtein) distance between a and b, counted in code points. It stops
// early and returns limit+1 once the distance is known to exceed limit.
func editDistance(a, b string, limit int) int {
	ra, rb := []rune(a), []rune(b)
	if d := len(ra) - len(rb); d > limit || -d > limit {
		return limit + 1
	}
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				v = min(v, prev2[j-2]+1)
			}
			cur[j] = v
			rowMin = min(rowMin, v)
		}
		if rowMin > limit {
			return limit + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

// fuzzyKeyword is a keyword prepared for fuzzy matching.
type fuzzyKeyword struct {
	plain string // normalized keyword, hyphens removed
	skel  string // visual skeleton
	dist  int    // allowed typo distance on the plain keyword
}

func newFuzzyKeyword(kw string) (fuzzyKeyword, bool) {
	plain := strings.ReplaceAll(kw, "-", "")
	if len([]rune(plain)) < minFuzzyKeyword {
		return fuzzyKeyword{}, false
	}
	return fuzzyKeyword{
		plain: plain,
		skel:  skeleton(plain),
		dist:  maxTypoDistance(len([]rune(plain))),
	}, true
}

// matchWhole reports how a whole token (one label or one hyphen-separated
// part of a label, already in Unicode form) imitates the keyword.
func (k fuzzyKeyword) matchWhole(token string) (string, bool) {
	flat := strings.ReplaceAll(token, "-", "")
	if flat == "" {
		return "", false
	}
	if flat == k.plain {
		if strings.Contains(token, "-") {
			return KindHyphenation, true
		}
		return "", false // the keyword itself; handled by the exact rules
	}
	skel := skeleton(flat)
	if skel == k.skel {
		return KindHomoglyph, true
	}
	// Typos are measured on the real characters, not the skeletons: stacking
	// a lookalike fold on top of an edit drifts too far from the brand.
	if k.dist > 0 && editDistance(flat, k.plain, k.dist) <= k.dist {
		return KindTypo, true
	}
	return "", false
}

// fuzzyClassify runs the fuzzy rules over the labels of an observed domain
// (Unicode form). The last label (the TLD) is skipped.
func (f *BrandFilter) fuzzyClassify(unicodeDomain string) (string, bool) {
	labels := strings.Split(unicodeDomain, ".")
	if len(labels) < 2 {
		return "", false
	}
	labels = labels[:len(labels)-1]
	for _, k := range f.fuzzy {
		for _, label := range labels {
			// 1. The whole label imitates the brand.
			if kind, ok := k.matchWhole(label); ok {
				return kind, true
			}
			// 2. One hyphen-separated token imitates the brand, the others
			//    are extra words (qaranti-giris, a1o1-kampanya).
			if strings.Contains(label, "-") {
				for _, tok := range strings.Split(label, "-") {
					if tok == "" {
						continue
					}
					if tok == k.plain {
						return KindCombosquat, true
					}
					if _, ok := k.matchWhole(tok); ok {
						return KindCombosquat, true
					}
				}
			}
			// 3. The skeleton of the brand appears inside the label with
			//    words glued on (qarantigiris). Exact skeleton only: an edit
			//    distance here would match far too much. Not for keywords of
			//    four characters or fewer: their skeletons ("alol" for a101)
			//    turn up inside ordinary words.
			if len(k.skel) < 5 {
				continue
			}
			if skel := skeleton(label); len(skel) > len(k.skel) && strings.Contains(skel, k.skel) &&
				!strings.Contains(strings.ReplaceAll(label, "-", ""), k.plain) {
				return KindCombosquat, true
			}
		}
	}
	return "", false
}
