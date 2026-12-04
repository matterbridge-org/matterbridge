package btelegram

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCaptionFits(t *testing.T) {
	// An emoji outside the Basic Multilingual Plane takes two UTF-16 code units.
	const emoji = "\U0001F600"

	tests := map[string]struct {
		caption string
		fits    bool
	}{
		"empty":                   {caption: "", fits: true},
		"at the limit":            {caption: strings.Repeat("a", captionLimit), fits: true},
		"over the limit":          {caption: strings.Repeat("a", captionLimit+1), fits: false},
		"emoji at the limit":      {caption: strings.Repeat(emoji, captionLimit/2), fits: true},
		"emoji counted as two":    {caption: strings.Repeat(emoji, captionLimit/2+1), fits: false},
		"multi-byte runes as one": {caption: strings.Repeat("é", captionLimit), fits: true},
	}

	for name, tc := range tests {
		assert.Equalf(t, tc.fits, captionFits(tc.caption), "case '%s' failed", name)
	}
}
