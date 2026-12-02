package btelegrammt

// Repairing entities that overlap or nest in ways Telegram doesn't allow. Ported from
// TDLib, which the Bot API server runs: fix_entities, are_entities_valid,
// remove_intersecting_entities, remove_entities_intersecting_blockquote, split_entities
// and resplit_entities in td/telegram/MessageEntity.cpp.

import "math"

// fixEntities sorts entities and makes them valid: continuous entities and block quotes
// that intersect are dropped, and splittable ones are split and merged around the rest.
func fixEntities(entities []parsedEntity) []parsedEntity {
	sortEntities(entities)

	if areEntitiesValid(entities) {
		return entities
	}

	var continuous, blockquotes, splittable []parsedEntity

	for _, e := range entities {
		switch {
		case e.kind.isSplittable():
			splittable = append(splittable, e)
		case e.kind.isBlockquote():
			blockquotes = append(blockquotes, e)
		default:
			continuous = append(continuous, e)
		}
	}

	continuous = removeIntersectingEntities(continuous)

	if len(blockquotes) > 0 {
		blockquotes = removeIntersectingEntities(blockquotes)
		continuous = removeEntitiesIntersectingBlockquote(continuous, blockquotes)
		continuous = append(continuous, blockquotes...)
		sortEntities(continuous)
	}

	return resplitEntities(splittable, continuous)
}

// areEntitiesValid reports whether sorted entities need no fixing.
func areEntitiesValid(entities []parsedEntity) bool {
	endPos := [len(splittableKinds)]int{-1, -1, -1, -1, -1}

	var stack []parsedEntity

	nestedMask := 0

	for _, e := range entities {
		for len(stack) > 0 && e.offset >= stack[len(stack)-1].end() {
			nestedMask -= stack[len(stack)-1].kind.mask()
			stack = stack[:len(stack)-1]
		}

		if len(stack) > 0 && !canNest(e, stack[len(stack)-1], nestedMask) {
			return false
		}

		if e.kind.isSplittable() {
			index := e.kind.splittableIndex()
			if endPos[index] >= e.offset {
				// It can be merged with the previous one.
				return false
			}

			endPos[index] = e.end()
		}

		stack = append(stack, e)
		nestedMask += e.kind.mask()
	}

	return true
}

// canNest reports whether e may sit inside parent, the innermost of the entities in
// nestedMask.
func canNest(e, parent parsedEntity, nestedMask int) bool {
	switch {
	case e.end() > parent.end():
		return false // intersects
	case nestedMask&e.kind.mask() != 0:
		return false // inside one of its own type
	case parent.kind.isPre():
		return false // pre and code contain nothing
	case e.kind.isPre() && nestedMask&^blockquoteMask != 0:
		return false // pre and code are inside nothing but a block quote
	case (e.kind.isContinuous() || e.kind.isBlockquote()) && nestedMask&continuousMask != 0:
		return false
	case e.kind.isBlockquote() && nestedMask&blockquoteMask != 0:
		return false
	case nestedMask&splittableMask != 0:
		return false // the outer one may need splitting
	default:
		return true
	}
}

// removeIntersectingEntities keeps the sorted entities that start after the end of every
// kept one before them.
func removeIntersectingEntities(entities []parsedEntity) []parsedEntity {
	lastEnd := 0
	kept := entities[:0]

	for _, e := range entities {
		if e.offset >= lastEnd {
			lastEnd = e.end()
			kept = append(kept, e)
		}
	}

	return kept
}

// removeEntitiesIntersectingBlockquote drops the entities that cross a block quote's edge;
// entities inside a block quote stay.
func removeEntitiesIntersectingBlockquote(entities, blockquotes []parsedEntity) []parsedEntity {
	if len(blockquotes) == 0 {
		return entities
	}

	quote := 0
	kept := entities[:0]

	for _, e := range entities {
		for quote < len(blockquotes) &&
			(!blockquotes[quote].kind.isBlockquote() || blockquotes[quote].end() <= e.offset) {
			quote++
		}

		if quote < len(blockquotes) {
			q := blockquotes[quote]
			if q.end() < e.end() || (e.offset < q.offset && q.offset < e.end()) {
				continue
			}
		}

		kept = append(kept, e)
	}

	return kept
}

// resplitEntities splits the splittable entities around the others and merges them in.
func resplitEntities(splittable, entities []parsedEntity) []parsedEntity {
	if len(splittable) == 0 {
		return entities
	}

	splittable = splitEntities(splittable, entities)
	if len(entities) == 0 {
		return splittable
	}

	entities = append(entities, splittable...)
	sortEntities(entities)

	return entities
}

// splitEntities merges overlapping and adjacent splittable entities of the same kind and
// splits them at the edges of the other entities, dropping the parts inside pre and code.
func splitEntities(entities, others []parsedEntity) []parsedEntity {
	s := splitter{entities: entities}

	var stack []parsedEntity

	addOffset := func(offset int) {
		for len(stack) > 0 && offset >= stack[len(stack)-1].end() {
			top := stack[len(stack)-1]
			oldSize := len(s.result)

			s.addEntities(top.end())

			if top.kind.isPre() {
				s.result = s.result[:oldSize]
			}

			stack = stack[:len(stack)-1]
		}

		s.addEntities(offset)
	}

	for _, other := range others {
		addOffset(other.offset)
		stack = append(stack, other)
	}

	addOffset(math.MaxInt32)

	sortEntities(s.result)

	return s.result
}

// splitter is the state of splitEntities: the open range of each splittable kind.
type splitter struct {
	entities []parsedEntity
	next     int
	beginPos [len(splittableKinds)]int
	endPos   [len(splittableKinds)]int
	result   []parsedEntity
}

// addEntities takes in the entities that start before endOffset and closes the ranges
// there.
func (s *splitter) addEntities(endOffset int) {
	for ; s.next < len(s.entities); s.next++ {
		e := s.entities[s.next]
		if e.offset >= endOffset {
			break
		}

		index := e.kind.splittableIndex()
		if e.offset <= s.endPos[index] && s.endPos[index] != 0 {
			s.endPos[index] = max(s.endPos[index], e.end())

			continue
		}

		s.flush(e.offset)
		s.beginPos[index], s.endPos[index] = e.offset, e.end()
	}

	s.flush(endOffset)
}

// flush emits the part of each open range before offset.
func (s *splitter) flush(offset int) {
	for index, kind := range splittableKinds {
		if s.endPos[index] == 0 || s.beginPos[index] >= offset {
			continue
		}

		if s.endPos[index] <= offset {
			s.result = append(s.result, parsedEntity{kind: kind, offset: s.beginPos[index],
				length: s.endPos[index] - s.beginPos[index]})
			s.beginPos[index], s.endPos[index] = 0, 0

			continue
		}

		s.result = append(s.result, parsedEntity{kind: kind, offset: s.beginPos[index],
			length: offset - s.beginPos[index]})
		s.beginPos[index] = offset
	}
}
