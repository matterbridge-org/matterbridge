package helper

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kyokomi/emoji/v2"
)

const variationSelector = "️"

// knownEmoji holds every emoji the library knows, without variation selectors or skin tones.
var knownEmoji = sync.OnceValue(func() map[string]struct{} {
	known := make(map[string]struct{})
	for _, char := range emoji.CodeMap() {
		known[emojiBase(char)] = struct{}{}
	}

	return known
})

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

func isSkinTone(s string) bool {
	r, size := utf8.DecodeRuneInString(s)

	return size == len(s) && isSkinToneRune(r)
}

func isSkinToneRune(r rune) bool {
	return r >= '\U0001F3FB' && r <= '\U0001F3FF'
}
