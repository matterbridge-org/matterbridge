package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Invisible characters, as UTF-8 bytes so they show in the source.
const (
	leftToRightMark = "\xe2\x80\x8e"
	rightToLeftMark = "\xe2\x80\x8f"
	zeroWidthNonJ   = "\xe2\x80\x8c"
	zeroWidthSpace  = "\xe2\x80\x8b"
	noBreakSpace    = "\xc2\xa0"
	byteOrderMark   = "\xef\xbb\xbf"

	fourLetters = "abcd"
)

func TestFixFormattedText(t *testing.T) {
	tests := map[string]struct {
		text     string
		entities []parsedEntity
		want     string
		wantEnts []parsedEntity
	}{
		"spaces and line breaks around the text go": {"  hi \n", nil, "hi", nil},
		"an entity loses the trimmed end": {
			"x\n", []parsedEntity{{kind: kindPre, offset: 0, length: 2}},
			"x", []parsedEntity{{kind: kindPre, offset: 0, length: 1}},
		},
		"an entity after the last character goes": {
			"a  ", []parsedEntity{{kind: kindBold, offset: 1, length: 2}},
			"a", nil,
		},
		"a trimmed start moves the entities": {
			"\n b", []parsedEntity{{kind: kindBold, offset: 2, length: 1}},
			"b", []parsedEntity{{kind: kindBold, offset: 0, length: 1}},
		},
		"control characters become spaces": {"a\tb\x01c", nil, "a b c", nil},
		"carriage returns go, entities follow": {
			"a\rb", []parsedEntity{{kind: kindBold, offset: 0, length: 3}},
			"ab", []parsedEntity{{kind: kindBold, offset: 0, length: 2}},
		},
		"overlapping entities of a splittable kind merge": {
			fourLetters, []parsedEntity{{kind: kindBold, offset: 0, length: 2}, {kind: kindBold, offset: 1, length: 2}},
			fourLetters, []parsedEntity{{kind: kindBold, offset: 0, length: 3}},
		},
		"nothing is formatted inside code": {
			fourLetters, []parsedEntity{{kind: kindCode, offset: 0, length: 4}, {kind: kindBold, offset: 1, length: 1}},
			fourLetters, []parsedEntity{{kind: kindCode, offset: 0, length: 4}},
		},
		"intersecting links keep the first": {
			"abcde", []parsedEntity{
				{kind: kindTextURL, offset: 0, length: 3, argument: "http://a.b/"},
				{kind: kindTextURL, offset: 2, length: 3, argument: "http://c.d/"},
			},
			"abcde", []parsedEntity{{kind: kindTextURL, offset: 0, length: 3, argument: "http://a.b/"}},
		},
		"a link without a URL goes": {
			"ab", []parsedEntity{{kind: kindTextURL, offset: 0, length: 2}},
			"ab", nil,
		},
		"repeated direction marks become non-joiners but the last": {
			"x" + leftToRightMark + rightToLeftMark, nil, "x" + zeroWidthNonJ + rightToLeftMark, nil,
		},
	}

	for name, tc := range tests {
		text, entities, err := fixFormattedText(tc.text, tc.entities)
		if assert.NoErrorf(t, err, "case '%s' failed", name) {
			assert.Equalf(t, tc.want, text, "case '%s' failed", name)

			if len(tc.wantEnts) == 0 {
				assert.Emptyf(t, entities, "case '%s' failed", name)
			} else {
				assert.Equalf(t, tc.wantEnts, entities, "case '%s' failed", name)
			}
		}
	}
}

func TestFixFormattedTextRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"empty":                 "",
		"spaces only":           " \n ",
		"invisible characters":  zeroWidthSpace + noBreakSpace + byteOrderMark,
		"invalid UTF-8":         "a\xffb",
		"carriage returns only": "\r\r",
	} {
		_, _, err := fixFormattedText(text, nil)
		assert.ErrorIsf(t, err, errBadText, "case '%s' is refused, as the Bot API does", name)
	}

	_, _, err := fixFormattedText("ab", []parsedEntity{{kind: kindBold, offset: 1, length: 5}})
	assert.ErrorIs(t, err, errBadText, "an entity past the end of the text is refused")
}

func TestInputEntities(t *testing.T) {
	entities := inputEntities([]parsedEntity{
		{kind: kindBold, offset: 0, length: 1},
		{kind: kindCode, offset: 2, length: 1},
	})
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityCode{Offset: 2, Length: 1},
		&tg.MessageEntityBold{Offset: 0, Length: 1},
	}, entities, "splittable entities come last, as TDLib sends them")

	var many []parsedEntity
	for i := range maxUserEntities + 1 {
		many = append(many, parsedEntity{kind: kindCode, offset: i, length: 1},
			parsedEntity{kind: kindCustomEmoji, offset: i, length: 1, emojiID: 1})
	}

	codes, emoji := 0, 0

	for _, e := range inputEntities(many) {
		switch e.(type) {
		case *tg.MessageEntityCode:
			codes++
		case *tg.MessageEntityCustomEmoji:
			emoji++
		}
	}

	assert.Equal(t, maxUserEntities, codes, "no more entities than the server's limit")
	assert.Equal(t, maxUserEntities+1, emoji, "custom emoji don't count towards the limit")
}

func TestFormatTextFixes(t *testing.T) {
	b := newTestBridge("MessageFormat=\"Markdown\"\n")

	text, entities, err := b.formatText("", "*a*\n```go\nx := 1\n```")
	require.NoError(t, err, "a code block at the end, with its line break, is sent")
	assert.Equal(t, "a\nx := 1", text)
	assert.Equal(t, []tg.MessageEntityClass{
		&tg.MessageEntityPre{Offset: 2, Length: 6, Language: "go"},
		&tg.MessageEntityBold{Offset: 0, Length: 1},
	}, entities)

	_, _, err = newTestBridge("").formatText("", " \n")
	assert.ErrorIs(t, err, errBadText, "plain text is cleaned and checked too")
}
