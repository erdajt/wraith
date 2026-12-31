package vim

import (
	"errors"
	"regexp/syntax"
	"slices"
	"strings"
)

// what \< and \> are in a pattern until it is known that they stand beside a letter of a word, where go's \b is enough.
const (
	wordStart = '\uFDD0'
	wordEnd   = '\uFDD1'
)

var wordMarks = strings.NewReplacer(string(wordStart), `\b`, string(wordEnd), `\b`)

// checkPattern writes the marks of words as go reads them, and tells whether the pattern can take a line break.
func checkPattern(source, pattern string) (string, bool, error) {
	parsed, err := syntax.Parse(source, syntax.Perl)
	if err != nil {
		return "", false, errors.New("the pattern is not valid: " + pattern)
	}
	if !marksFit(parsed, false, false) {
		return "", false, errors.New(`\< is not supported here, only before a letter of a word, and \> only after one`)
	}
	return wordMarks.Replace(source), takesBreak(parsed), nil
}

// takesBreak reports whether a match can hold a line break, or depends on where the text ends.
func takesBreak(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpLiteral:
		return slices.Contains(re.Rune, '\n')
	case syntax.OpCharClass:
		return within(re.Rune, '\n')
	case syntax.OpAnyChar, syntax.OpEndText:
		return true
	}
	return slices.ContainsFunc(re.Sub, takesBreak)
}

// marksFit reports whether a letter of a word comes after each \< and before each \>. before and after say whether one
// stands around the part that is looked at.
func marksFit(re *syntax.Regexp, before, after bool) bool {
	switch re.Op {
	case syntax.OpLiteral:
		for i, r := range re.Rune {
			left, right := before, after
			if i > 0 {
				left = isASCIIWord(re.Rune[i-1])
			}
			if i < len(re.Rune)-1 {
				right = isASCIIWord(re.Rune[i+1])
			}
			if r == wordStart && !right || r == wordEnd && !left {
				return false
			}
		}
	case syntax.OpConcat:
		for i, sub := range re.Sub {
			right := after
			for _, next := range slices.Backward(re.Sub[i+1:]) {
				right = beginsWord(next, right, false)
			}
			if !marksFit(sub, before, right) {
				return false
			}
			before = beginsWord(sub, before, true)
		}
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		return marksFit(re.Sub[0], false, false)
	default:
		return !slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return !marksFit(sub, before, after) })
	}
	return true
}

// beginsWord reports whether all that a part matches begins with a letter of a word, or ends with one. beyond is the
// same of what comes next, which counts where the part can match nothing.
func beginsWord(re *syntax.Regexp, beyond, ends bool) bool {
	switch re.Op {
	case syntax.OpLiteral:
		if ends {
			return isASCIIWord(re.Rune[len(re.Rune)-1])
		}
		return isASCIIWord(re.Rune[0])
	case syntax.OpCharClass:
		for i := 0; i < len(re.Rune); i += 2 {
			for r := re.Rune[i]; r <= re.Rune[i+1]; r++ {
				if !isASCIIWord(r) {
					return false
				}
			}
		}
		return len(re.Rune) > 0
	case syntax.OpCapture, syntax.OpPlus:
		return beginsWord(re.Sub[0], beyond, ends)
	case syntax.OpStar, syntax.OpQuest:
		return beyond && beginsWord(re.Sub[0], beyond, ends)
	case syntax.OpRepeat:
		return (beyond || re.Min > 0) && beginsWord(re.Sub[0], beyond, ends)
	case syntax.OpConcat:
		subs := slices.Clone(re.Sub)
		if !ends {
			slices.Reverse(subs)
		}
		for _, sub := range subs {
			beyond = beginsWord(sub, beyond, ends)
		}
		return beyond
	case syntax.OpAlternate:
		return !slices.ContainsFunc(re.Sub, func(sub *syntax.Regexp) bool { return !beginsWord(sub, beyond, ends) })
	case syntax.OpAnyCharNotNL, syntax.OpAnyChar, syntax.OpNoMatch:
		return false
	}
	return beyond
}

func within(ranges []rune, r rune) bool {
	for i := 0; i < len(ranges); i += 2 {
		if ranges[i] <= r && r <= ranges[i+1] {
			return true
		}
	}
	return false
}

func isASCIIWord(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
