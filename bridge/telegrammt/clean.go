package btelegrammt

// Cleaning message text as the Bot API does. Ported from TDLib, which the Bot API server
// runs: clean_input_string_with_entities in td/telegram/MessageEntity.cpp;
// clean_input_string, replace_offending_characters and strip_empty_characters (for
// is_empty_string) in td/telegram/misc.cpp.

import (
	"fmt"
	"unicode/utf8"
)

// cleanByte reports what cleaning does with the byte at pos: the number of following bytes
// it removes with it (-1 to keep it), and the byte to write instead, if any.
//
// Control characters but "\n" become spaces, "\r" goes, and so do U+2028 to U+202E (line
// and paragraph separators, direction marks) and the combining marks U+0333, U+033F,
// U+030A.
func cleanByte(text string, pos int) (int, byte, bool) {
	c := text[pos]

	switch {
	case c <= ' ' && c != '\n' && c != '\r':
		return 0, ' ', true
	case c == '\r':
		return 0, 0, false
	case c == 0xE2 && pos+2 < len(text) && text[pos+1] == 0x80 && 0xA8 <= text[pos+2] && text[pos+2] <= 0xAE:
		return 2, 0, false
	case c == 0xCC && pos+1 < len(text) && (text[pos+1] == 0xB3 || text[pos+1] == 0xBF || text[pos+1] == 0x8A):
		return 1, 0, false
	default:
		return -1, c, true
	}
}

// cleanInputString cleans a text without entities, as clean_input_string, and reports
// false if it isn't UTF-8.
func cleanInputString(text string) (string, bool) {
	if !utf8.ValidString(text) {
		return "", false
	}

	result := make([]byte, 0, len(text))

	for pos := 0; pos < len(text); pos++ {
		skip, c, write := cleanByte(text, pos)
		if skip > 0 {
			pos += skip
		}

		if write {
			result = append(result, c)
		}

		if len(result) >= lengthLimit-3 && result[len(result)-1]&0xC0 != 0x80 {
			result = result[:len(result)-1]

			break
		}
	}

	replaceOffendingCharacters(result)

	return string(result), true
}

// openClean is an entity that cleanInputStringWithEntities is inside.
type openClean struct {
	index         int
	skippedBefore int // UTF-16 code units removed before it
}

// entityCleaner moves sorted entities along as cleaning removes characters.
type entityCleaner struct {
	entities     []parsedEntity
	stack        []openClean
	next         int
	utf16Offset  int
	utf16Skipped int
}

// atCharacter closes the entities that end and opens those that start at the character at
// byte pos, at the current UTF-16 offset.
func (c *entityCleaner) atCharacter(pos int) error {
	for len(c.stack) > 0 {
		top := c.stack[len(c.stack)-1]

		e := &c.entities[top.index]
		if c.utf16Offset < e.end() {
			break
		}

		if c.utf16Offset != e.end() {
			return fmt.Errorf("%w: Entity beginning at UTF-16 offset %d ends in a middle of a UTF-16 symbol at byte offset %d",
				errBadText, e.offset, pos)
		}

		e.offset -= top.skippedBefore
		e.length -= c.utf16Skipped - top.skippedBefore
		c.stack = c.stack[:len(c.stack)-1]
	}

	for c.next < len(c.entities) && c.utf16Offset >= c.entities[c.next].offset {
		if c.utf16Offset != c.entities[c.next].offset {
			return fmt.Errorf("%w: Entity begins in a middle of a UTF-16 symbol at byte offset %d", errBadText, pos)
		}

		c.stack = append(c.stack, openClean{index: c.next, skippedBefore: c.utf16Skipped})
		c.next++
	}

	return nil
}

// count adds a byte to the UTF-16 offset: kept, written instead of a control character,
// or removed.
func (c *entityCleaner) count(b byte, skip int, write bool) {
	switch {
	case write && skip < 0:
		c.utf16Offset += utf16Units(b)
	case write:
		c.utf16Offset++ // a control character, now a space
	default:
		c.utf16Offset++ // "\r" or one of the removed BMP characters
		c.utf16Skipped++
	}
}

// finish reports entities that start or end after the end of the text.
func (c *entityCleaner) finish() error {
	if c.next != len(c.entities) {
		return fmt.Errorf("%w: Entity begins after the end of the text at UTF-16 offset %d",
			errBadText, c.entities[c.next].offset)
	}

	if len(c.stack) > 0 {
		e := c.entities[c.stack[len(c.stack)-1].index]

		return fmt.Errorf("%w: Entity beginning at UTF-16 offset %d ends after the end of the text at UTF-16 offset %d",
			errBadText, e.offset, e.end())
	}

	return nil
}

// cleanInputStringWithEntities cleans a text as cleanInputString and moves the sorted
// entities to the same characters. Entities must not split a UTF-16 character.
func cleanInputStringWithEntities(text string, entities []parsedEntity) (string, error) {
	cleaner := entityCleaner{entities: entities}
	result := make([]byte, 0, len(text))

	for pos := 0; pos <= len(text); pos++ {
		if byteAt(text, pos)&0xC0 != 0x80 {
			err := cleaner.atCharacter(pos)
			if err != nil {
				return "", err
			}
		}

		if pos == len(text) {
			break
		}

		skip, out, write := cleanByte(text, pos)
		cleaner.count(text[pos], skip, write)

		if skip > 0 {
			pos += skip
		}

		if write {
			result = append(result, out)
		}
	}

	err := cleaner.finish()
	if err != nil {
		return "", err
	}

	replaceOffendingCharacters(result)

	return string(result), nil
}

// replaceOffendingCharacters turns each left-to-right or right-to-left mark followed by
// another into a zero width non-joiner, keeping the last of a run.
func replaceOffendingCharacters(s []byte) {
	isMark := func(pos int) bool {
		third := byteAt(s, pos+2)

		return byteAt(s, pos) == 0xE2 && byteAt(s, pos+1) == 0x80 && (third == 0x8E || third == 0x8F)
	}

	for pos := 0; pos < len(s); pos++ {
		if !isMark(pos) {
			continue
		}

		for isMark(pos + 3) {
			s[pos+2] = 0x8C
			pos += 3
		}

		pos += 2
	}
}

// isEmptyText reports whether a cleaned text has only characters that show nothing, as
// TDLib's is_empty_string. Cleaning has already turned other control characters into
// spaces and removed "\r".
func isEmptyText(text string) bool {
	for _, r := range text {
		if !isEmptyRune(r) {
			return false
		}
	}

	return true
}

func isEmptyRune(r rune) bool {
	switch {
	case r == ' ', r == '\n', r == '\t', r == '\v', r == 0:
		return true
	case r == 0x1680, r == 0x180E, r == 0x202F, r == 0x205F, r == 0x2800, r == 0x3000, r == 0xFFFC:
		return true // spaces of other widths and blanks
	case 0x2000 <= r && r <= 0x200F:
		return true // spaces of other widths, zero width characters and direction marks
	case r == 0x202E, r == 0xFEFF, r == 0xA0:
		return true // right-to-left override, byte order mark, no-break space
	case 0xE0000 <= r && r <= 0xE007F:
		return true // tags
	default:
		return false
	}
}
