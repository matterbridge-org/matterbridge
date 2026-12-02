package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type markdownCase struct {
	input    string
	text     string
	entities []tg.MessageEntityClass
}

func checkMarkdown(t *testing.T, parse func(string) (string, []parsedEntity, error), cases map[string]markdownCase) {
	t.Helper()

	for name, tc := range cases {
		text, parsed, err := parse(tc.input)
		if assert.NoErrorf(t, err, "case '%s' failed", name) {
			assert.Equalf(t, tc.text, text, "case '%s' failed", name)
			assert.Equalf(t, tc.entities, asTelegram(parsed), "case '%s' failed", name)
		}
	}
}

// asTelegram converts entities in their order.
func asTelegram(parsed []parsedEntity) []tg.MessageEntityClass {
	var entities []tg.MessageEntityClass
	for _, e := range parsed {
		entities = append(entities, e.telegram())
	}

	return entities
}

func TestParseMarkdown(t *testing.T) {
	checkMarkdown(t, parseMarkdown, map[string]markdownCase{
		"styles": {"*bold* _italic_ `code`", "bold italic code", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 4},
			&tg.MessageEntityItalic{Offset: 5, Length: 6},
			&tg.MessageEntityCode{Offset: 12, Length: 4},
		}},
		"escapes":                         {`\*not bold\* \_ \[`, "*not bold* _ [", nil},
		"other characters need no escape": {"a.b (c) #d", "a.b (c) #d", nil},
		"link": {"[site](example.com)", "site", []tg.MessageEntityClass{
			&tg.MessageEntityTextURL{Offset: 0, Length: 4, URL: "http://example.com/"},
		}},
		// TDLib reads a link's text as its URL from the buffer it's rewriting, which then
		// holds "ttps://example.com/aa": the link fails the check and only the text stays.
		"link without a URL":      {"[https://example.com/a]", "https://example.com/a", nil},
		"invalid link is dropped": {"[bad](notalink)", "bad", nil},
		"mention": {"[ann](tg://user?id=123)", "ann", []tg.MessageEntityClass{
			&tg.InputMessageEntityMentionName{Offset: 0, Length: 3, UserID: &tg.InputUser{UserID: 123}},
		}},
		"pre with language": {"```go\nx := 1\n```", "x := 1\n", []tg.MessageEntityClass{
			&tg.MessageEntityPre{Offset: 0, Length: 7, Language: "go"},
		}},
		"offsets count UTF-16": {"😀 é *x*", "😀 é x", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 5, Length: 1},
		}},
		"empty entity is dropped": {"**x", "x", nil},
	})

	_, _, err := parseMarkdown("*open")
	assert.ErrorIs(t, err, errParseEntities, "an unclosed entity is refused, as the Bot API does")
}

func TestParseMarkdownV2(t *testing.T) {
	checkMarkdown(t, parseMarkdownV2, map[string]markdownCase{
		"nested styles": {"*bold _italic_*", "bold italic", []tg.MessageEntityClass{
			&tg.MessageEntityBold{Offset: 0, Length: 11},
			&tg.MessageEntityItalic{Offset: 5, Length: 6},
		}},
		"underline, strikethrough, spoiler": {"__u__ ~s~ ||sp||", "u s sp", []tg.MessageEntityClass{
			&tg.MessageEntityUnderline{Offset: 0, Length: 1},
			&tg.MessageEntityStrike{Offset: 2, Length: 1},
			&tg.MessageEntitySpoiler{Offset: 4, Length: 2},
		}},
		"escapes": {`a\.b \* \\`, `a.b * \`, nil},
		"only ` is reserved in code": {"`co.de_`", "co.de_", []tg.MessageEntityClass{
			&tg.MessageEntityCode{Offset: 0, Length: 6},
		}},
		"link with an escaped )": {`[x](http://a.b/\))`, "x", []tg.MessageEntityClass{
			&tg.MessageEntityTextURL{Offset: 0, Length: 1, URL: "http://a.b/)"},
		}},
		"block quote": {">quote\nnext", "quote\nnext", []tg.MessageEntityClass{
			&tg.MessageEntityBlockquote{Offset: 0, Length: 6},
		}},
		"expandable block quote": {">quote||", "quote", []tg.MessageEntityClass{
			&tg.MessageEntityBlockquote{Collapsed: true, Offset: 0, Length: 5},
		}},
		"custom emoji": {"![👍](tg://emoji?id=5368324170671202286)", "👍", []tg.MessageEntityClass{
			&tg.MessageEntityCustomEmoji{Offset: 0, Length: 2, DocumentID: 5368324170671202286},
		}},
		"date": {"![t](tg://time?unix=1700000000&format=wDT)", "t", []tg.MessageEntityClass{
			&tg.MessageEntityFormattedDate{DayOfWeek: true, LongDate: true, LongTime: true, Offset: 0, Length: 1, Date: 1700000000},
		}},
	})

	for name, input := range map[string]string{
		"reserved character": "a.b",
		"unclosed entity":    "*bold",
		"> inside a line":    "a > b",
		"unclosed URL":       "[x](http://a.b",
	} {
		_, _, err := parseMarkdownV2(input)
		assert.ErrorIsf(t, err, errParseEntities, "case '%s' is refused, as the Bot API does", name)
	}

	_, _, err := parseMarkdownV2("ok *bold")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "Can't find end of Bold entity at byte offset 3", "errors match the Bot API's")
}

func TestCheckedLink(t *testing.T) {
	for input, want := range map[string]string{
		"example.com":                  "http://example.com/",
		"HTTPS://Example.COM/Path":     "https://example.com/Path",
		"http://user@a.b:8080/x y":     "http://user@a.b:8080/x%20y",
		"http://[::1]/":                "http://[::1]/",
		"tg://resolve?domain=x":        "tg://resolve?domain=x",
		"ftp://a.b":                    "",
		"localhost":                    "",
		"http://a.b:0/":                "",
		"http://a.b:65536/":            "",
		"http://a%zz.b/":               "",
		"tg://user?id=1&x=https://a.b": "tg://user?id=1&x=https://a.b",
	} {
		assert.Equalf(t, want, checkedLink(input), "checkedLink(%q)", input)
	}
}

func TestLinkUserID(t *testing.T) {
	for input, want := range map[string]int64{
		"tg://user?id=123":           123,
		"TG:USER?ID=5":               5,
		"tg://user/?x=1&id=7#frag":   7,
		"tg://user?id=0123":          0,
		"tg://user?id=1099511627776": 0,
		"tg://users?id=1":            0,
		"https://t.me/user?id=1":     0,
	} {
		assert.Equalf(t, want, linkUserID(input), "linkUserID(%q)", input)
	}
}
