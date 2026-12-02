package btelegrammt

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/gotd/td/tg"
)

// marker is text inserted around an entity's range when a message goes to the gateway.
type marker struct {
	pos     int // UTF-16 offset in the message text
	closing bool
	other   int // the other end of the entity, to nest markers that share a position
	index   int // the entity's index, to keep equal entities in order
	text    string
}

// entityMarkers returns the text the Bot API bridge put around an entity for the other
// bridges: Markdown-like marks for styles, and a text link's URL after its text.
func entityMarkers(entity tg.MessageEntityClass) (string, string, bool) {
	switch e := entity.(type) {
	case *tg.MessageEntityBold:
		return "*", "*", true
	case *tg.MessageEntityItalic:
		return "_", "_", true
	case *tg.MessageEntityStrike:
		return "~", "~", true
	case *tg.MessageEntityCode:
		return "`", "`", true
	case *tg.MessageEntityPre:
		return "```\n", "```\n", true
	case *tg.MessageEntityTextURL:
		return "", " (" + e.URL + ")", true
	default:
		return "", "", false
	}
}

// span is the range of an entity with the text marking it.
type span struct {
	start, end  int
	open, close string
	mergeable   bool // a style, whose touching pieces are one range
	index       int
}

// entitySpans returns the entities that are marked, within the text. Telegram apps built
// on TDLib, like the Bot API, send a style around a nested one in pieces ("bold " and
// "italic" for bold with italic inside), so touching or overlapping pieces of one style
// become one range, which keeps the marks nested.
func entitySpans(entities []tg.MessageEntityClass, length int) []span {
	var spans []span

	for i, entity := range entities {
		open, closing, ok := entityMarkers(entity)
		start, end := entity.GetOffset(), entity.GetOffset()+entity.GetLength()

		if !ok || start < 0 || entity.GetLength() <= 0 || end > length {
			continue
		}

		_, isLink := entity.(*tg.MessageEntityTextURL)
		_, isPre := entity.(*tg.MessageEntityPre)
		spans = append(spans, span{start: start, end: end, open: open, close: closing,
			mergeable: !isLink && !isPre && open != "`", index: i})
	}

	slices.SortStableFunc(spans, func(a, b span) int { return cmp.Compare(a.start, b.start) })

	merged := spans[:0]

	for _, s := range spans {
		if s.mergeable {
			if j := slices.IndexFunc(merged, func(m span) bool {
				return m.mergeable && m.open == s.open && s.start <= m.end
			}); j >= 0 {
				merged[j].end = max(merged[j].end, s.end)

				continue
			}
		}

		merged = append(merged, s)
	}

	return merged
}

// markEntities writes a message's formatting into its text for the other bridges. Markers
// that share a position nest: an entity closes before the next one opens, and an inner
// entity closes before the one around it.
func markEntities(text string, entities []tg.MessageEntityClass) string {
	units := utf16.Encode([]rune(text))

	var markers []marker

	for _, s := range entitySpans(entities, len(units)) {
		markers = append(markers,
			marker{pos: s.start, closing: false, other: s.end, index: s.index, text: s.open},
			marker{pos: s.end, closing: true, other: s.start, index: s.index, text: s.close})
	}

	if len(markers) == 0 {
		return text
	}

	slices.SortStableFunc(markers, compareMarkers)

	var b strings.Builder

	last := 0

	for _, m := range markers {
		b.WriteString(string(utf16.Decode(units[last:m.pos])))
		b.WriteString(m.text)
		last = m.pos
	}

	b.WriteString(string(utf16.Decode(units[last:])))

	return b.String()
}

// compareMarkers orders markers by position; at one position, closing ones first, the
// inner one first, then opening ones, the outer one first.
func compareMarkers(a, b marker) int {
	if c := cmp.Compare(a.pos, b.pos); c != 0 {
		return c
	}

	if a.closing != b.closing {
		if a.closing {
			return -1
		}

		return 1
	}

	if a.closing {
		// The one that opened last closes first.
		if c := cmp.Compare(b.other, a.other); c != 0 {
			return c
		}

		return cmp.Compare(b.index, a.index)
	}

	// The one that closes last opens first.
	if c := cmp.Compare(b.other, a.other); c != 0 {
		return c
	}

	return cmp.Compare(a.index, b.index)
}
