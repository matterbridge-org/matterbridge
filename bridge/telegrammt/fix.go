package btelegrammt

// What the Bot API does to every message text after parsing it and before sending it.
// Ported from TDLib, which the Bot API server runs: fix_formatted_text,
// clean_input_string_with_entities and remove_invalid_entities in
// td/telegram/MessageEntity.cpp; clean_input_string, replace_offending_characters and
// is_empty_string in td/telegram/misc.cpp. Detecting links, mentions and the like
// (find_entities) isn't ported: TDLib doesn't send those entities to the server.

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// lengthLimit is TDLib's limit of a message text in bytes, the server's.
const lengthLimit = 35000

// maxEntityPosition is TDLib's limit of an entity's offset and length.
const maxEntityPosition = 1000000

var errBadText = errors.New("bad message text")

// fixFormattedText cleans a message text and its entities as the Bot API does: control
// characters become spaces, "\r" and some invisible characters go, entities are repaired,
// surrounding spaces and line breaks are trimmed, and an empty text is refused.
func fixFormattedText(text string, entities []parsedEntity) (string, []parsedEntity, error) {
	result, entities, err := cleanText(text, entities)
	if err != nil {
		return "", nil, err
	}

	entities, lastPos, lastUTF16 := removeInvalidEntities(result, entities)
	if lastUTF16 == -1 {
		return "", nil, fmt.Errorf("%w: Text must be non-empty", errBadText)
	}

	// Removed characters can make entities share an end, or need joining again.
	entities = fixEntities(entities)

	result, entities = trimText(result[:lastPos+1], entities, lastUTF16)

	if isEmptyText(result) {
		return "", nil, fmt.Errorf("%w: Text must be non-empty", errBadText)
	}

	if len(result) > lengthLimit {
		result, entities = truncateText(result, entities)
	}

	return result, entities, nil
}

// cleanText checks the text and entities and cleans the text, keeping the entities on
// the same characters.
func cleanText(text string, entities []parsedEntity) (string, []parsedEntity, error) {
	if len(entities) == 0 {
		result, ok := cleanInputString(text)
		if !ok {
			return "", nil, fmt.Errorf("%w: Strings must be encoded in UTF-8", errBadText)
		}

		return result, nil, nil
	}

	if !utf8.ValidString(text) {
		return "", nil, fmt.Errorf("%w: Strings must be encoded in UTF-8", errBadText)
	}

	for _, e := range entities {
		if e.offset < 0 || e.offset > maxEntityPosition {
			return "", nil, fmt.Errorf("%w: Receive an entity with incorrect offset %d", errBadText, e.offset)
		}

		if e.length < 0 || e.length > maxEntityPosition {
			return "", nil, fmt.Errorf("%w: Receive an entity with incorrect length %d", errBadText, e.length)
		}
	}

	entities = fixEntities(removeEmptyEntities(entities))

	result, err := cleanInputStringWithEntities(text, entities)

	return result, entities, err
}

// trimText drops the spaces and line breaks around a text cut after its last other
// character at lastUTF16, and shortens or drops the entities to match.
func trimText(text string, entities []parsedEntity, lastUTF16 int) (string, []parsedEntity) {
	for len(entities) > 0 && entities[len(entities)-1].offset > lastUTF16 {
		entities = entities[:len(entities)-1]
	}

	needSort := false

	for i := range entities {
		if entities[i].end() > lastUTF16+1 {
			entities[i].length = lastUTF16 + 1 - entities[i].offset
			needSort = true
		}
	}

	if needSort {
		sortEntities(entities)
	}

	// As TDLib, this compares a byte position with a UTF-16 offset: before the first other
	// character, both count the same single-byte spaces and line breaks.
	firstEntityBegin := len(text)
	if len(entities) > 0 {
		firstEntityBegin = entities[0].offset
	}

	first := 0
	for first < firstEntityBegin && (text[first] == ' ' || text[first] == '\n') {
		first++
	}

	if first == 0 {
		return text, entities
	}

	for i := range entities {
		entities[i].offset -= first
	}

	return text[first:], entities
}

// truncateText cuts a text to the length limit at a character boundary and drops the
// entities that don't fit.
func truncateText(text string, entities []parsedEntity) (string, []parsedEntity) {
	size := lengthLimit
	for text[size]&0xC0 == 0x80 {
		size--
	}

	text = text[:size]
	length := utf16Length(text)

	kept := entities[:0]

	for _, e := range entities {
		if e.end() <= length {
			kept = append(kept, e)
		}
	}

	return text, kept
}

func utf16Length(text string) int {
	length := 0
	for i := range len(text) {
		length += utf16Units(text[i])
	}

	return length
}

// removeEmptyEntities drops entities without length or a valid target.
func removeEmptyEntities(entities []parsedEntity) []parsedEntity {
	kept := entities[:0]

	for _, e := range entities {
		empty := e.length <= 0

		switch e.kind {
		case kindTextURL:
			empty = empty || e.argument == ""
		case kindMentionName:
			empty = empty || e.userID <= 0 || e.userID > maxUserID
		case kindCustomEmoji:
			empty = empty || e.emojiID == 0
		case kindFormattedDate:
			empty = empty || e.date.date <= 0
		default:
		}

		if !empty {
			kept = append(kept, e)
		}
	}

	return kept
}

// removeInvalidEntities drops empty entities and finds the last character that isn't a
// space or line break: its byte position and UTF-16 offset, -1 if there is none.
func removeInvalidEntities(text string, entities []parsedEntity) ([]parsedEntity, int, int) {
	if len(entities) == 0 {
		for pos := len(text) - 1; pos >= 0; pos-- {
			if text[pos] != '\n' && text[pos] != ' ' {
				return entities, pos, 0
			}
		}

		return entities, len(text), -1
	}

	entities = removeEmptyEntities(entities)

	lastPos, lastUTF16, utf16Offset := len(text), -1, 0

	for pos := 0; pos < len(text); pos++ {
		c := text[pos]
		if c != '\n' && c != ' ' {
			for byteAt(text, pos+1)&0xC0 == 0x80 {
				pos++
			}

			if c >= 0xF0 {
				utf16Offset++
			}

			lastPos, lastUTF16 = pos, utf16Offset
		}

		utf16Offset++
	}

	return entities, lastPos, lastUTF16
}
