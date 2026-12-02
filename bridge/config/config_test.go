package config

import (
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
)

func TestGetStringSlice2D(t *testing.T) {
	logger, hook := test.NewNullLogger()
	cfg := NewConfigFromString(logger, []byte(`
[general]
ReplaceMessages=[["a", "b"], ["c", "d"]]
ExtractNicks="not an array"
`))

	value, ok := cfg.GetStringSlice2D("general.ReplaceMessages")
	assert.True(t, ok)
	assert.Equal(t, [][]string{{"a", "b"}, {"c", "d"}}, value)
	assert.Empty(t, hook.AllEntries(), "a valid value is read without errors")

	value, ok = cfg.GetStringSlice2D("general.ReplaceNicks")
	assert.False(t, ok)
	assert.Nil(t, value)
	assert.Empty(t, hook.AllEntries(), "an unset key is not an error")

	value, ok = cfg.GetStringSlice2D("general.ExtractNicks")
	assert.False(t, ok)
	assert.Nil(t, value)

	if assert.Len(t, hook.AllEntries(), 1, "a value of the wrong type is reported") {
		assert.Equal(t, logrus.ErrorLevel, hook.LastEntry().Level)
	}
}
