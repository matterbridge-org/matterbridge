package helper

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSingleReaction(t *testing.T) {
	type step struct {
		emoji     string
		add       bool
		wantShown string
		changed   bool
	}

	const heart = "❤"

	tests := map[string][]step{
		"the first reaction is shown": {
			{thumbsUp, true, thumbsUp, true},
		},
		"the newest reaction replaces the shown one": {
			{thumbsUp, true, thumbsUp, true},
			{heart, true, heart, true},
		},
		"removing the shown reaction brings back the one before": {
			{thumbsUp, true, thumbsUp, true},
			{heart, true, heart, true},
			{heart, false, thumbsUp, true},
		},
		"removing a hidden reaction changes nothing": {
			{thumbsUp, true, thumbsUp, true},
			{heart, true, heart, true},
			{thumbsUp, false, heart, false},
			{heart, false, "", true},
		},
		"adding the shown reaction again changes nothing": {
			{thumbsUp, true, thumbsUp, true},
			{thumbsUp, true, thumbsUp, false},
		},
		"a removal on an unknown message removes the bot's reaction": {
			{thumbsUp, false, "", true},
		},
	}

	for name, steps := range tests {
		s := NewSingleReaction(10)

		for i, st := range steps {
			shown, changed := s.Update("message", st.emoji, st.add)
			assert.Equalf(t, st.wantShown, shown, "case '%s' step %d failed", name, i+1)
			assert.Equalf(t, st.changed, changed, "case '%s' step %d failed", name, i+1)
		}
	}
}
