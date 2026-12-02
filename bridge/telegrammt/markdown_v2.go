package btelegrammt

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/gotd/td/tg"
)

const (
	reservedV2     = "_*[]()~`>#+-=|{}.!\n"
	reservedV2Code = "`"
)

// openEntity is a MarkdownV2 entity whose end isn't reached yet.
type openEntity struct {
	kind       entityKind
	argument   string
	offset     int // in UTF-16 code units of the result
	byteOffset int // in the input, for error messages
	beginPos   int // in the result
}

// markdownV2 is the state of parseMarkdownV2.
type markdownV2 struct {
	text        []byte
	resultSize  int
	utf16Offset int
	entities    []parsedEntity
	open        []openEntity

	haveBlockquote     bool
	canStartBlockquote bool
}

func errReserved(c byte) error {
	return fmt.Errorf("%w: Character '%c' is reserved and must be escaped with the preceding '\\'",
		errParseEntities, c)
}

func errNoEnd(e openEntity) error {
	return fmt.Errorf("%w: Can't find end of %s entity at byte offset %d", errParseEntities, e.kind, e.byteOffset)
}

// parseMarkdownV2 parses the Bot API's MarkdownV2: *bold*, _italic_, __underline__,
// ~strikethrough~, ||spoiler||, `code`, ```pre```, [text](url), ![emoji](tg://emoji?id=),
// >block quotes, with every reserved character escaped by \.
func parseMarkdownV2(input string) (string, []tg.MessageEntityClass, error) {
	p := markdownV2{text: []byte(input), canStartBlockquote: true}

	for i := 0; i < len(p.text); i++ {
		var err error

		i, err = p.step(i)
		if err != nil {
			return "", nil, err
		}
	}

	err := p.finish()
	if err != nil {
		return "", nil, err
	}

	return string(p.text[:p.resultSize]), telegramEntities(p.entities), nil
}

func (p *markdownV2) write(c byte) {
	p.text[p.resultSize] = c
	p.resultSize++
}

func (p *markdownV2) top() *openEntity {
	return &p.open[len(p.open)-1]
}

// step handles the character at i and returns the index of the last character it used.
func (p *markdownV2) step(i int) (int, error) {
	c := p.text[i]

	if next := byteAt(p.text, i+1); c == '\\' && next > 0 && next <= 126 {
		i++
		p.utf16Offset++
		p.write(p.text[i])

		if p.text[i] != '\r' {
			p.canStartBlockquote = p.text[i] == '\n'
		}

		return i, nil
	}

	reserved := reservedV2

	if len(p.open) > 0 {
		switch p.top().kind {
		case kindCode, kindPre, kindPreCode:
			reserved = reservedV2Code
		default:
		}
	}

	if strings.IndexByte(reserved, c) < 0 {
		if c&0xC0 != 0x80 {
			p.utf16Offset += utf16Units(c)
			if c != '\r' {
				p.canStartBlockquote = false
			}
		}

		p.write(c)

		return i, nil
	}

	if p.isEnd(i) {
		return p.closeEntity(i)
	}

	return p.openEntity(i)
}

// isEnd reports whether the reserved character at i ends the innermost open entity.
func (p *markdownV2) isEnd(i int) bool {
	if len(p.open) == 0 {
		return false
	}

	if p.haveBlockquote && p.text[i] == '\n' && (i+1 == len(p.text) || p.text[i+1] != '>') {
		return true
	}

	kind := p.top().kind

	marker, ok := closingMarkers[kind]
	if !ok || !bytes.HasPrefix(p.text[i:], []byte(marker)) {
		return false
	}

	// "__" ends an underline, not an italic.
	return kind != kindItalic || byteAt(p.text, i+1) != '_'
}

// closingMarkers end each MarkdownV2 entity; a block quote ends at a line break.
var closingMarkers = map[entityKind]string{
	kindBold:          "*",
	kindItalic:        "_",
	kindCode:          "`",
	kindPre:           "```",
	kindPreCode:       "```",
	kindTextURL:       "]",
	kindCustomEmoji:   "]",
	kindUnderline:     "__",
	kindStrikethrough: "~",
	kindSpoiler:       "||",
}

// openEntity starts the entity whose marker is at i, or handles a line break or block
// quote marker that starts none.
func (p *markdownV2) openEntity(i int) (int, error) {
	c, next := p.text[i], byteAt(p.text, i+1)
	e := openEntity{byteOffset: i}

	switch c {
	case '\n', '>':
		return p.lineMarker(i)
	case '_':
		e.kind = kindItalic

		if next == '_' {
			e.kind = kindUnderline
			i++
		}
	case '*':
		e.kind = kindBold
	case '~':
		e.kind = kindStrikethrough
	case '|', '!':
		// "||" opens a spoiler and "![" a custom emoji; alone, they're reserved.
		if (c == '|' && next != '|') || (c == '!' && next != '[') {
			return i, errReserved(c)
		}

		e.kind = kindSpoiler
		if c == '!' {
			e.kind = kindCustomEmoji
		}

		i++
	case '[':
		e.kind = kindTextURL
	case '`':
		i = p.openCode(i, &e)
	default:
		return i, errReserved(c)
	}

	p.push(e)

	return i, nil
}

func (p *markdownV2) push(e openEntity) {
	e.offset, e.beginPos = p.utf16Offset, p.resultSize
	p.open = append(p.open, e)
}

// openCode opens `code` or a ```pre``` block with its language, and returns the index of
// the last character of the opening marker.
func (p *markdownV2) openCode(i int, e *openEntity) int {
	e.kind = kindCode

	if byteAt(p.text, i+1) != '`' || byteAt(p.text, i+2) != '`' {
		return i
	}

	e.kind = kindPre

	e.argument, i = preLanguage(p.text, i+3)
	if e.argument != "" {
		e.kind = kindPreCode
	}

	return skipPreNewline(p.text, i) - 1
}

// lineMarker handles a line break, and a ">" that starts a block quote at the start of a
// line.
func (p *markdownV2) lineMarker(i int) (int, error) {
	if p.text[i] == '\n' {
		p.utf16Offset++
		p.write('\n')
		p.canStartBlockquote = true

		return i, nil
	}

	if !p.canStartBlockquote {
		return i, errReserved('>')
	}

	if !p.haveBlockquote {
		p.haveBlockquote = true
		p.push(openEntity{kind: kindBlockQuote, byteOffset: i})
	}

	return i, nil
}

// closeEntity ends the innermost open entity at the marker at i.
func (p *markdownV2) closeEntity(i int) (int, error) {
	c := p.text[i]
	top := *p.top()
	kind := top.kind

	if c == '\n' && kind != kindBlockQuote {
		var err error

		top, err = p.closeExpandable(i, top)
		if err != nil {
			return i, err
		}

		kind = kindExpandableBlockQuote
	}

	e := parsedEntity{kind: kind, argument: top.argument}
	skip := p.utf16Offset == top.offset

	switch kind {
	case kindUnderline, kindSpoiler:
		i++
	case kindPre, kindPreCode:
		i += 2
	case kindTextURL:
		var err error

		e, skip, i, err = p.closeLink(i, top, skip)
		if err != nil {
			return i, err
		}
	case kindCustomEmoji:
		var err error

		e, i, err = p.closeCustomEmoji(i)
		if err != nil {
			return i, err
		}
	case kindBlockQuote, kindExpandableBlockQuote:
		p.haveBlockquote = false
		p.write(c)
		p.canStartBlockquote = true
		p.utf16Offset++
		skip = false
	default:
	}

	if !skip {
		e.offset, e.length = top.offset, p.utf16Offset-top.offset
		p.entities = append(p.entities, e)
	}

	p.open = p.open[:len(p.open)-1]

	return i, nil
}

// closeExpandable handles a line break that ends a block quote while top, another entity,
// is open: that is only allowed for a "||" right before the line break, which makes the
// quote expandable. It returns the block quote.
func (p *markdownV2) closeExpandable(i int, top openEntity) (openEntity, error) {
	spoilerMarker := top.byteOffset == i-2 ||
		(top.byteOffset == i-3 && p.resultSize != 0 && p.text[p.resultSize-1] == '\r')
	if top.kind != kindSpoiler || !spoilerMarker {
		return top, errNoEnd(top)
	}

	p.open = p.open[:len(p.open)-1]
	if len(p.open) == 0 {
		return top, errNoEnd(top)
	}

	if p.top().kind != kindBlockQuote {
		return top, errNoEnd(*p.top())
	}

	return *p.top(), nil
}

// closeLink ends a [text](url) link: without (url), the text is the URL.
func (p *markdownV2) closeLink(i int, top openEntity, skip bool) (parsedEntity, bool, int, error) {
	var url string

	if byteAt(p.text, i+1) != '(' {
		url = string(p.text[top.beginPos:p.resultSize])
	} else {
		var err error

		url, i, err = p.readURL(i + 2)
		if err != nil {
			return parsedEntity{}, skip, i, err
		}
	}

	e, ok := linkEntity(url)

	return e, skip || !ok, i, nil
}

// closeCustomEmoji ends a ![emoji](tg://emoji?id=…) or ![text](tg://time?unix=…).
func (p *markdownV2) closeCustomEmoji(i int) (parsedEntity, int, error) {
	if byteAt(p.text, i+1) != '(' {
		return parsedEntity{}, i, fmt.Errorf("%w: The entity must contain a tg://emoji or tg://time URL",
			errParseEntities)
	}

	url, i, err := p.readURL(i + 2)
	if err != nil {
		return parsedEntity{}, i, err
	}

	if id, ok := linkCustomEmojiID(url); ok {
		return parsedEntity{kind: kindCustomEmoji, emojiID: id}, i, nil
	}

	if date, ok := linkFormattedDate(url); ok {
		return parsedEntity{kind: kindFormattedDate, date: date}, i, nil
	}

	return parsedEntity{}, i, fmt.Errorf("%w: Invalid tg://emoji or tg://time URL specified", errParseEntities)
}

// readURL reads a URL up to its closing ")" from i, undoing \ escapes, and returns it with
// the index of the ")".
func (p *markdownV2) readURL(i int) (string, int, error) {
	begin := i

	var url []byte

	for i < len(p.text) && p.text[i] != ')' {
		if next := byteAt(p.text, i+1); p.text[i] == '\\' && next > 0 && next <= 126 {
			url = append(url, next)
			i += 2

			continue
		}

		url = append(url, p.text[i])
		i++
	}

	if byteAt(p.text, i) != ')' {
		return "", i, fmt.Errorf("%w: Can't find end of a URL at byte offset %d", errParseEntities, begin)
	}

	return string(url), i, nil
}

// finish closes a block quote that runs to the end of the text and checks that every other
// entity was closed.
func (p *markdownV2) finish() error {
	if p.haveBlockquote && len(p.open) > 0 {
		kind := kindBlockQuote

		if top := p.top(); top.kind == kindSpoiler && top.byteOffset == len(p.text)-2 {
			p.open = p.open[:len(p.open)-1]
			kind = kindExpandableBlockQuote
		}

		if len(p.open) > 0 && p.top().kind == kindBlockQuote {
			top := p.top()
			if length := p.utf16Offset - top.offset; length != 0 {
				p.entities = append(p.entities, parsedEntity{kind: kind, offset: top.offset, length: length})
			}

			p.open = p.open[:len(p.open)-1]
		}
	}

	if len(p.open) > 0 {
		return errNoEnd(*p.top())
	}

	return nil
}
