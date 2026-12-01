package helper

import (
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kyokomi/emoji/v2"
)

const (
	variationSelector = "️"
	skinToneLightest  = '\U0001F3FB'
	skinToneDarkest   = '\U0001F3FF'
)

// knownEmoji maps every emoji the library knows, without variation selectors or skin
// tones, to its fully qualified form: the library's form with the most variation selectors.
var knownEmoji = sync.OnceValue(func() map[string]string {
	known := make(map[string]string)

	for _, char := range emoji.CodeMap() {
		// Some emoji only exist with a skin tone in the library.
		char = strings.Map(func(r rune) rune {
			if isSkinToneRune(r) {
				return -1
			}

			return r
		}, char)

		base := emojiBase(char)
		if qualified, ok := known[base]; !ok || moreQualified(char, qualified) {
			known[base] = char
		}
	}

	return known
})

// emojiNames maps every emoji the library knows, without variation selectors or skin tones,
// to its sorted short names.
var emojiNames = sync.OnceValue(func() map[string][]string {
	names := make(map[string][]string)

	for name, char := range emoji.CodeMap() {
		if hasSkinTone(char) {
			continue
		}

		base := emojiBase(char)
		names[base] = append(names[base], strings.Trim(name, ":"))
	}

	for _, n := range names {
		slices.Sort(n)
	}

	return names
})

// EmojiNames returns the short names of an emoji without colons, sorted, for platforms that
// use names. Skin tones are left out; SkinTone returns them.
func EmojiNames(s string) []string {
	return slices.Clone(emojiNames()[emojiBase(s)])
}

// SkinTone returns the skin tone of an emoji from 1 (lightest) to 5 (darkest), or 0 for none.
func SkinTone(s string) int {
	for _, r := range s {
		if isSkinToneRune(r) {
			return int(r-skinToneLightest) + 1
		}
	}

	return 0
}

func moreQualified(a, b string) bool {
	if na, nb := strings.Count(a, variationSelector), strings.Count(b, variationSelector); na != nb {
		return na > nb
	}

	return a < b
}

// QualifyEmoji adds the variation selectors NormalizeEmoji removed, for platforms that only
// accept an emoji in its fully qualified form. Emoji with a skin tone are returned as they
// are, because the skin tone takes the selector's place.
func QualifyEmoji(s string) string {
	if hasSkinTone(s) {
		return s
	}

	if qualified, ok := knownEmoji()[emojiBase(s)]; ok {
		return qualified
	}

	return s
}

// NormalizeEmoji returns the Unicode form of a reaction emoji, without variation selectors.
// It accepts the emoji itself, a short name with or without colons ("thumbsup", ":+1:") and
// a Slack-style skin tone suffix ("+1::skin-tone-2"). It returns false for custom emoji and
// for anything else that isn't a standard emoji.
func NormalizeEmoji(s string) (string, bool) {
	base := emojiBase(s)
	if base == "" {
		// Empty, or a skin tone or variation selector on its own.
		return "", false
	}

	if _, ok := knownEmoji()[base]; ok {
		return strings.ReplaceAll(s, variationSelector, ""), true
	}

	char, ok := emojiFromName(s)
	if !ok || emojiBase(char) == "" {
		return "", false
	}

	return char, true
}

func emojiFromName(name string) (string, bool) {
	base, tone, hasTone := strings.Cut(strings.Trim(name, ":"), "::")

	char, ok := emoji.CodeMap()[":"+base+":"]
	if !ok {
		return "", false
	}

	char = strings.ReplaceAll(char, variationSelector, "")
	if !hasTone {
		return char, true
	}

	modifier, ok := emoji.CodeMap()[":"+tone+":"]
	if !ok || !isSkinTone(modifier) {
		return "", false
	}

	// The skin tone follows the first character, also in sequences joined by U+200D.
	_, size := utf8.DecodeRuneInString(char)

	return char[:size] + modifier + char[size:], true
}

// emojiBase strips variation selectors and skin tones, so that every form of an emoji
// compares equal.
func emojiBase(s string) string {
	return strings.Map(func(r rune) rune {
		if string(r) == variationSelector || isSkinToneRune(r) {
			return -1
		}

		return r
	}, s)
}

func hasSkinTone(s string) bool {
	return strings.ContainsFunc(s, isSkinToneRune)
}

func isSkinTone(s string) bool {
	r, size := utf8.DecodeRuneInString(s)

	return size == len(s) && isSkinToneRune(r)
}

func isSkinToneRune(r rune) bool {
	return r >= skinToneLightest && r <= skinToneDarkest
}
