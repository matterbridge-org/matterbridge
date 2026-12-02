package btelegrammt

// MessageFormat "Markdown" and "MarkdownV2" as the Bot API parses them, which is not
// CommonMark: in both, *text* is bold. Ported from TDLib, which the Bot API server runs:
// parse_markdown and parse_markdown_v2 in td/telegram/MessageEntity.cpp. Like TDLib, the
// parsers work on the text in place, reading ahead of where they write, and one rule
// depends on that: a legacy [text] link without a URL takes its URL from that buffer.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gotd/td/telegram/message/entity"
	"github.com/gotd/td/tg"
)

var errParseEntities = errors.New("can't parse entities")

type entityKind int

const (
	kindBold entityKind = iota
	kindItalic
	kindUnderline
	kindStrikethrough
	kindSpoiler
	kindCode
	kindPre
	kindPreCode
	kindTextURL
	kindCustomEmoji
	kindFormattedDate
	kindBlockQuote
	kindExpandableBlockQuote
)

// String returns TDLib's name for the entity type, used in its error messages.
func (k entityKind) String() string {
	return [...]string{
		"Bold", "Italic", "Underline", "Strikethrough", "Spoiler", "Code", "Pre", "PreCode",
		"TextUrl", "CustomEmoji", "Date", "BlockQuote", "ExpandableBlockQuote",
	}[k]
}

// parsedEntity is an entity found by a parser, before it becomes a Telegram entity.
type parsedEntity struct {
	kind     entityKind
	offset   int
	length   int
	argument string // the language of PreCode, the URL of TextUrl
	userID   int64  // a tg://user link: a mention of that user
	emojiID  int64
	date     formattedDate
}

func (e parsedEntity) telegram() tg.MessageEntityClass {
	offset, length := e.offset, e.length

	switch {
	case e.userID != 0:
		return &tg.InputMessageEntityMentionName{Offset: offset, Length: length, UserID: &tg.InputUser{UserID: e.userID}}
	case e.emojiID != 0:
		return &tg.MessageEntityCustomEmoji{Offset: offset, Length: length, DocumentID: e.emojiID}
	case e.date.date != 0:
		return &tg.MessageEntityFormattedDate{
			Relative: e.date.flags&dateRelative != 0, ShortTime: e.date.flags&dateShortTime != 0,
			LongTime: e.date.flags&dateLongTime != 0, ShortDate: e.date.flags&dateShortDate != 0,
			LongDate: e.date.flags&dateLongDate != 0, DayOfWeek: e.date.flags&dateDayOfWeek != 0,
			Offset: offset, Length: length, Date: e.date.date,
		}
	}

	switch e.kind {
	case kindBold:
		return &tg.MessageEntityBold{Offset: offset, Length: length}
	case kindItalic:
		return &tg.MessageEntityItalic{Offset: offset, Length: length}
	case kindUnderline:
		return &tg.MessageEntityUnderline{Offset: offset, Length: length}
	case kindStrikethrough:
		return &tg.MessageEntityStrike{Offset: offset, Length: length}
	case kindSpoiler:
		return &tg.MessageEntitySpoiler{Offset: offset, Length: length}
	case kindCode:
		return &tg.MessageEntityCode{Offset: offset, Length: length}
	case kindPre, kindPreCode:
		return &tg.MessageEntityPre{Offset: offset, Length: length, Language: e.argument}
	case kindTextURL:
		return &tg.MessageEntityTextURL{Offset: offset, Length: length, URL: e.argument}
	case kindExpandableBlockQuote:
		return &tg.MessageEntityBlockquote{Collapsed: true, Offset: offset, Length: length}
	default:
		return &tg.MessageEntityBlockquote{Offset: offset, Length: length}
	}
}

func telegramEntities(parsed []parsedEntity) []tg.MessageEntityClass {
	if len(parsed) == 0 {
		return nil
	}

	entities := make([]tg.MessageEntityClass, 0, len(parsed))
	for _, e := range parsed {
		entities = append(entities, e.telegram())
	}

	entity.SortEntities(entities)

	return entities
}

// utf16Units returns how many UTF-16 code units the UTF-8 sequence starting with byte c
// adds: Telegram counts entity offsets and lengths in UTF-16.
func utf16Units(c byte) int {
	switch {
	case c&0xC0 == 0x80:
		return 0
	case c >= 0xF0:
		return 2
	default:
		return 1
	}
}

// skipPreNewline skips one line break after the opening ``` and language of a code block.
func skipPreNewline(text []byte, i int) int {
	c := byteAt(text, i)
	if c != '\n' && c != '\r' {
		return i
	}

	if next := byteAt(text, i+1); (next == '\n' || next == '\r') && c != next {
		return i + 2
	}

	return i + 1
}

// preLanguage reads the language after an opening ```, as both parsers do: it returns the
// language and the index after it, or "" and i when there is none.
func preLanguage(text []byte, i int) (string, int) {
	end := i
	for !isSpace(byteAt(text, end)) && byteAt(text, end) != '`' {
		end++
	}

	if i != end && end < len(text) && text[end] != '`' {
		return string(text[i:end]), end
	}

	return "", i
}

// linkEntity returns the entity of a link to url: a mention for a tg://user link, else a
// link to the checked URL. It reports false when the Bot API drops the link.
func linkEntity(url string) (parsedEntity, bool) {
	if userID := linkUserID(url); userID != 0 {
		return parsedEntity{kind: kindTextURL, userID: userID}, true
	}

	url = checkedLink(url)
	if url == "" {
		return parsedEntity{}, false
	}

	return parsedEntity{kind: kindTextURL, argument: url}, true
}

// parseMarkdown parses the Bot API's legacy Markdown: *bold*, _italic_, `code`,
// ```pre```, [text](url), with \ escaping only _ * ` [.
func parseMarkdown(input string) (string, []tg.MessageEntityClass, error) {
	p := markdownV1{text: []byte(input)}

	for i := 0; i < len(p.text); i++ {
		c, next := p.text[i], byteAt(p.text, i+1)

		switch {
		case c == '\\' && strings.IndexByte(markersV1, next) >= 0:
			i++
			p.utf16Offset++
			p.write(next)
		case strings.IndexByte(markersV1, c) < 0:
			p.utf16Offset += utf16Units(c)
			p.write(c)
		default:
			var err error

			i, err = p.entity(i)
			if err != nil {
				return "", nil, err
			}
		}
	}

	return string(p.text[:p.resultSize]), telegramEntities(p.entities), nil
}

// markersV1 are the characters that start a legacy Markdown entity.
const markersV1 = "_*`["

// markdownV1 is the state of parseMarkdown.
type markdownV1 struct {
	text        []byte
	resultSize  int
	utf16Offset int
	entities    []parsedEntity
}

func (p *markdownV1) write(c byte) {
	p.text[p.resultSize] = c
	p.resultSize++
}

// entity reads the entity starting at i and returns the index of its last character.
func (p *markdownV1) entity(i int) (int, error) {
	c, beginPos := p.text[i], i

	endCharacter, isPre, language := c, false, ""
	if c == '[' {
		endCharacter = ']'
	}

	i++

	if c == '`' && byteAt(p.text, i) == '`' && byteAt(p.text, i+1) == '`' {
		isPre = true
		language, i = preLanguage(p.text, i+2)
		i = skipPreNewline(p.text, i)
	}

	entityOffset := p.utf16Offset
	for i < len(p.text) && (p.text[i] != endCharacter ||
		(isPre && (byteAt(p.text, i+1) != '`' || byteAt(p.text, i+2) != '`'))) {
		p.utf16Offset += utf16Units(p.text[i])
		p.write(p.text[i])
		i++
	}

	if i >= len(p.text) {
		return i, fmt.Errorf("%w: Can't find end of the entity starting at byte offset %d",
			errParseEntities, beginPos)
	}

	if entityOffset != p.utf16Offset {
		e, ok := markdownEntity(p.text, c, isPre, language, beginPos, &i)
		if ok {
			e.offset, e.length = entityOffset, p.utf16Offset-entityOffset
			p.entities = append(p.entities, e)
		}
	}

	if isPre {
		i += 2
	}

	return i, nil
}

// markdownEntity returns the legacy Markdown entity that opened with c and ends at *i,
// moving *i past a link's (url).
func markdownEntity(text []byte, c byte, isPre bool, language string, beginPos int, i *int) (parsedEntity, bool) {
	switch c {
	case '_':
		return parsedEntity{kind: kindItalic}, true
	case '*':
		return parsedEntity{kind: kindBold}, true
	case '[':
		var url []byte

		if byteAt(text, *i+1) != '(' {
			// The link text is the URL.
			url = append(url, text[beginPos+1:*i]...)
		} else {
			*i += 2
			for *i < len(text) && text[*i] != ')' {
				url = append(url, text[*i])
				*i++
			}
		}

		return linkEntity(string(url))
	default:
		switch {
		case !isPre:
			return parsedEntity{kind: kindCode}, true
		case language == "":
			return parsedEntity{kind: kindPre}, true
		default:
			return parsedEntity{kind: kindPreCode, argument: language}, true
		}
	}
}
