package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
)

func TestMarkEntities(t *testing.T) {
	tests := map[string]struct {
		text     string
		entities []tg.MessageEntityClass
		want     string
	}{
		"no entities": {"plain", nil, "plain"},
		"styles": {"a b c d", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 1},
			&tg.MessageEntityItalic{Offset: 2, Length: 1},
			&tg.MessageEntityStrike{Offset: 4, Length: 1},
			&tg.MessageEntityCode{Offset: 6, Length: 1},
		}, "*a* _b_ ~c~ `d`"},
		"code block": {"x := 1", []tg.MessageEntityClass{
			&tg.MessageEntityPre{Offset: 0, Length: 6, Language: "go"},
		}, "```\nx := 1```\n"},
		"a text link keeps its URL": {"see site now", []tg.MessageEntityClass{
			&tg.MessageEntityTextURL{Offset: 4, Length: 4, URL: "https://example.com/"},
		}, "see site (https://example.com/) now"},
		"nested styles": {"bold italic", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 11},
			&tg.MessageEntityItalic{Offset: 5, Length: 6},
		}, "*bold _italic_*"},
		"a style sent in pieces around a nested one": {"bold and italic", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 9},
			&tg.MessageEntityBold{Offset: 9, Length: 6},
			&tg.MessageEntityItalic{Offset: 9, Length: 6},
		}, "*bold and _italic_*"},
		"overlapping pieces of one style": {"abcd", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 2},
			&tg.MessageEntityBold{Offset: 1, Length: 3},
		}, "*abcd*"},
		"separate code spans stay apart": {"a b", []tg.MessageEntityClass{
			&tg.MessageEntityCode{Offset: 0, Length: 1},
			&tg.MessageEntityCode{Offset: 2, Length: 1},
		}, "`a` `b`"},
		"styles on one range": {"both", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 4},
			&tg.MessageEntityItalic{Offset: 0, Length: 4},
		}, "*_both_*"},
		"adjacent styles": {"ab", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 1},
			&tg.MessageEntityItalic{Offset: 1, Length: 1},
		}, "*a*_b_"},
		"offsets count UTF-16": {"😀 hi", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 3, Length: 2},
		}, "😀 *hi*"},
		"styles the other bridges don't get stay plain": {"under spoil", []tg.MessageEntityClass{
			&tg.MessageEntityUnderline{Offset: 0, Length: 5},
			&tg.MessageEntitySpoiler{Offset: 6, Length: 5},
		}, "under spoil"},
		"an entity past the end is ignored": {"ab", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 1, Length: 5},
		}, "ab"},
	}

	for name, tc := range tests {
		assert.Equalf(t, tc.want, markEntities(tc.text, tc.entities), "case '%s' failed", name)
	}
}

func TestToRemoteMarksEntities(t *testing.T) {
	m := testMessage(&tg.PeerChat{ChatID: testChatID}, &tg.PeerUser{UserID: testUserID}, "hi there")
	m.Entities = []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 2}}

	rmsg, ok := newTestBridge("").toRemote(testEntities(), m)
	if assert.True(t, ok) {
		assert.Equal(t, "*hi* there", rmsg.Text, "formatting reaches the gateway")
	}
}
