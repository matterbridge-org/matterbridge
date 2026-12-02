package btelegrammt

// Message entities as TDLib handles them between parsing and sending: its type groups,
// sort order and the conversion to what the server gets. Ported from TDLib, which the Bot
// API server runs: td/telegram/MessageEntity.cpp (get_type_priority, operator<, the
// get_*_entities_mask groups and get_input_message_entities).

import (
	"cmp"
	"slices"

	"github.com/gotd/td/tg"
)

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
	kindMentionName
	kindCustomEmoji
	kindFormattedDate
	kindBlockQuote
	kindExpandableBlockQuote
)

// String returns TDLib's name for the entity type, used in its error messages.
func (k entityKind) String() string {
	return [...]string{
		"Bold", "Italic", "Underline", "Strikethrough", "Spoiler", "Code", "Pre", "PreCode",
		"TextUrl", "MentionName", "CustomEmoji", "Date", "BlockQuote", "ExpandableBlockQuote",
	}[k]
}

// priority is TDLib's MessageEntity::get_type_priority: lower sorts first among entities
// with the same offset and length.
func (k entityKind) priority() int {
	return [...]int{90, 91, 92, 93, 94, 20, 11, 10, 49, 49, 99, 30, 0, 0}[k]
}

func (k entityKind) mask() int {
	return 1 << k
}

// TDLib's entity type groups, for the kinds a message can carry.
var (
	splittableMask = kindBold.mask() | kindItalic.mask() | kindUnderline.mask() | kindStrikethrough.mask() |
		kindSpoiler.mask()
	blockquoteMask = kindBlockQuote.mask() | kindExpandableBlockQuote.mask()
	continuousMask = kindTextURL.mask() | kindMentionName.mask() | kindCustomEmoji.mask()
	preMask        = kindPre.mask() | kindCode.mask() | kindPreCode.mask() | kindFormattedDate.mask()
)

// splittableKinds are the kinds that can be split and merged, in TDLib's index order.
var splittableKinds = [...]entityKind{kindBold, kindItalic, kindUnderline, kindStrikethrough, kindSpoiler}

func (k entityKind) isSplittable() bool { return k.mask()&splittableMask != 0 }
func (k entityKind) isBlockquote() bool { return k.mask()&blockquoteMask != 0 }
func (k entityKind) isContinuous() bool { return k.mask()&continuousMask != 0 }
func (k entityKind) isPre() bool        { return k.mask()&preMask != 0 }

// splittableIndex is the index of a splittable kind in splittableKinds.
func (k entityKind) splittableIndex() int {
	return slices.Index(splittableKinds[:], k)
}

// parsedEntity is a message entity before it becomes a Telegram one.
type parsedEntity struct {
	kind     entityKind
	offset   int // in UTF-16 code units
	length   int
	argument string // the language of PreCode, the URL of TextUrl
	userID   int64  // the user of MentionName
	emojiID  int64
	date     formattedDate
}

func (e parsedEntity) end() int {
	return e.offset + e.length
}

// sortEntities sorts as TDLib's MessageEntity::operator<: by offset, then longest first,
// then by priority.
func sortEntities(entities []parsedEntity) {
	slices.SortStableFunc(entities, func(a, b parsedEntity) int {
		if c := cmp.Compare(a.offset, b.offset); c != 0 {
			return c
		}

		if c := cmp.Compare(b.length, a.length); c != 0 {
			return c
		}

		return cmp.Compare(a.kind.priority(), b.kind.priority())
	})
}

func (e parsedEntity) telegram() tg.MessageEntityClass {
	offset, length := e.offset, e.length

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
	case kindMentionName:
		// Bots use a zero access hash for users they have none for (core.telegram.org/api/peers).
		return &tg.InputMessageEntityMentionName{Offset: offset, Length: length, UserID: &tg.InputUser{UserID: e.userID}}
	case kindCustomEmoji:
		return &tg.MessageEntityCustomEmoji{Offset: offset, Length: length, DocumentID: e.emojiID}
	case kindFormattedDate:
		return &tg.MessageEntityFormattedDate{
			Relative: e.date.flags&dateRelative != 0, ShortTime: e.date.flags&dateShortTime != 0,
			LongTime: e.date.flags&dateLongTime != 0, ShortDate: e.date.flags&dateShortDate != 0,
			LongDate: e.date.flags&dateLongDate != 0, DayOfWeek: e.date.flags&dateDayOfWeek != 0,
			Offset: offset, Length: length, Date: e.date.date,
		}
	case kindExpandableBlockQuote:
		return &tg.MessageEntityBlockquote{Collapsed: true, Offset: offset, Length: length}
	default:
		return &tg.MessageEntityBlockquote{Offset: offset, Length: length}
	}
}

// fromTelegram converts an entity made by gotd's HTML parser. It reports false for kinds
// that aren't sent, such as auto-detected links, as TDLib only sends user entities.
func fromTelegram(entity tg.MessageEntityClass) (parsedEntity, bool) {
	e := parsedEntity{offset: entity.GetOffset(), length: entity.GetLength()}

	if kind, ok := styleKind(entity); ok {
		e.kind = kind

		return e, true
	}

	switch v := entity.(type) {
	case *tg.MessageEntityPre:
		e.kind, e.argument = kindPre, v.Language
		if v.Language != "" {
			e.kind = kindPreCode
		}
	case *tg.MessageEntityTextURL:
		e.kind, e.argument = kindTextURL, v.URL
	case *tg.InputMessageEntityMentionName:
		user, ok := v.UserID.(*tg.InputUser)
		if !ok {
			return e, false
		}

		e.kind, e.userID = kindMentionName, user.UserID
	case *tg.MessageEntityCustomEmoji:
		e.kind, e.emojiID = kindCustomEmoji, v.DocumentID
	case *tg.MessageEntityBlockquote:
		e.kind = kindBlockQuote
		if v.Collapsed {
			e.kind = kindExpandableBlockQuote
		}
	case *tg.MessageEntityFormattedDate:
		e.kind, e.date = kindFormattedDate, dateOf(v)
	default:
		return e, false
	}

	return e, true
}

// styleKind returns the kind of an entity that carries nothing but its range.
func styleKind(entity tg.MessageEntityClass) (entityKind, bool) {
	switch entity.(type) {
	case *tg.MessageEntityBold:
		return kindBold, true
	case *tg.MessageEntityItalic:
		return kindItalic, true
	case *tg.MessageEntityUnderline:
		return kindUnderline, true
	case *tg.MessageEntityStrike:
		return kindStrikethrough, true
	case *tg.MessageEntitySpoiler:
		return kindSpoiler, true
	case *tg.MessageEntityCode:
		return kindCode, true
	default:
		return 0, false
	}
}

func dateOf(v *tg.MessageEntityFormattedDate) formattedDate {
	d := formattedDate{date: v.Date}

	for flag, set := range map[int]bool{
		dateRelative: v.Relative, dateShortTime: v.ShortTime, dateLongTime: v.LongTime,
		dateShortDate: v.ShortDate, dateLongDate: v.LongDate, dateDayOfWeek: v.DayOfWeek,
	} {
		if set {
			d.flags |= flag
		}
	}

	return d
}

// maxUserEntities is the server's limit of entities in a message, custom emoji excepted.
const maxUserEntities = 100

// inputEntities returns the entities to send, as TDLib's get_input_message_entities: the
// splittable ones last, split again, and no more than the server's limit.
func inputEntities(entities []parsedEntity) []tg.MessageEntityClass {
	var (
		result     []tg.MessageEntityClass
		splittable []parsedEntity
	)

	count := 0

	for _, e := range entities {
		switch {
		case e.kind.isSplittable():
			splittable = append(splittable, e)
		case e.kind == kindCustomEmoji:
			result = append(result, e.telegram())
		case count < maxUserEntities:
			count++

			result = append(result, e.telegram())
		}
	}

	for _, e := range splitEntities(splittable, nil) {
		if count >= maxUserEntities {
			break
		}

		count++

		result = append(result, e.telegram())
	}

	return result
}
