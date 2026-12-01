package helper

import (
	"strings"
	"testing"

	"github.com/kyokomi/emoji/v2"
	"github.com/stretchr/testify/assert"
)

const thumbsUp = "👍"

func TestNormalizeEmojiForms(t *testing.T) {
	tests := map[string]struct {
		input string
		want  string
	}{
		"character":                 {input: thumbsUp, want: thumbsUp},
		"bare name":                 {input: "thumbsup", want: thumbsUp},
		"name in colons":            {input: ":+1:", want: thumbsUp},
		"variation selector":        {input: "❤️", want: "❤"},
		"name with selector in map": {input: "heart", want: "❤"},
		"character with skin tone":  {input: "👍🏽", want: "👍🏽"},
		"slack skin tone":           {input: "+1::skin-tone-4", want: "👍🏽"},
		"skin tone in a sequence":   {input: "woman_technologist::skin-tone-4", want: "👩🏽‍💻"},
	}

	for name, tc := range tests {
		got, ok := NormalizeEmoji(tc.input)
		assert.Truef(t, ok, "case '%s' failed", name)
		assert.Equalf(t, tc.want, got, "case '%s' failed", name)
	}
}

func TestNormalizeEmojiRejects(t *testing.T) {
	tests := map[string]string{
		"empty":                       "",
		"discord custom emoji":        "blobcat:123456789",
		"custom name":                 "partyparrot",
		"plain text":                  "lol",
		"skin tone alone":             "🏽",
		"skin tone name alone":        "skin-tone-4",
		"unknown skin tone":           "+1::skin-tone-9",
		"skin tone suffix not a tone": "+1::heart",
	}

	for name, input := range tests {
		_, ok := NormalizeEmoji(input)
		assert.Falsef(t, ok, "case '%s' failed", name)
	}
}

// Every name the emoji library knows must give the same result as its character.
func TestNormalizeEmojiNamesMatchCharacters(t *testing.T) {
	for name, char := range emoji.CodeMap() {
		if isSkinTone(char) {
			continue
		}

		fromChar, ok := NormalizeEmoji(char)
		assert.Truef(t, ok, "%s (%q) not accepted", name, char)

		fromName, ok := NormalizeEmoji(strings.Trim(name, ":"))
		assert.Truef(t, ok, "%s not accepted", name)
		assert.Equalf(t, fromChar, fromName, "%s and its character differ", name)
		assert.NotContainsf(t, fromName, variationSelector, "%s keeps a variation selector", name)
	}
}

func TestQualifyEmoji(t *testing.T) {
	assert.Equal(t, "❤️", QualifyEmoji("❤"), "heart gets its selector back")
	assert.Equal(t, "👍🏽", QualifyEmoji("👍🏽"), "skin tones stay as they are")
	assert.Equal(t, "not an emoji", QualifyEmoji("not an emoji"), "unknown text stays as it is")
}

// Qualifying a normalised emoji must give back a form at least as qualified as any the
// library has.
func TestQualifyEmojiRestoresSelectors(t *testing.T) {
	for name, char := range emoji.CodeMap() {
		if hasSkinTone(char) {
			continue
		}

		normalised, _ := NormalizeEmoji(char)
		qualified := QualifyEmoji(normalised)

		assert.Equalf(t, emojiBase(char), emojiBase(qualified), "%s changed into another emoji", name)
		assert.GreaterOrEqualf(t, strings.Count(qualified, variationSelector), strings.Count(char, variationSelector),
			"%s lost variation selectors", name)
	}
}

// Every name in the library must be found again from its emoji.
func TestEmojiNamesFindEveryName(t *testing.T) {
	for name, char := range emoji.CodeMap() {
		if hasSkinTone(char) {
			continue
		}

		normalised, _ := NormalizeEmoji(char)
		assert.Containsf(t, EmojiNames(normalised), strings.Trim(name, ":"), "%s not found from %q", name, normalised)
	}
}

func TestSkinTone(t *testing.T) {
	assert.Equal(t, 0, SkinTone(thumbsUp), "no skin tone")
	assert.Equal(t, 1, SkinTone("👍🏻"), "lightest")
	assert.Equal(t, 5, SkinTone("👍🏿"), "darkest")
	assert.Equal(t, EmojiNames(thumbsUp), EmojiNames("👍🏽"), "names leave the skin tone out")
	assert.Contains(t, EmojiNames(thumbsUp), "+1", "names come without colons")
}
