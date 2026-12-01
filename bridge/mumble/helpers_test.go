package bmumble

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

// extractFiles moves the files into messages of their own and removes them from the
// message, without changing the Extra map the gateway shares with other destinations.
func TestExtractFilesKeepsSharedFiles(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")

	var image, link config.FileInfo

	image.Name = "image.png"
	image.Data = &png
	link.Name = "file.txt"
	link.URL = "https://example.com/file.txt"

	var (
		b   Bmumble
		msg config.Message
	)

	files := []any{image, link}
	shared := map[string][]any{"file": files}
	msg.Extra = shared

	messages := b.extractFiles(&msg)

	assert.Len(t, messages, len(files), "every file should become a message")
	assert.NotContains(t, msg.Extra, "file", "the message itself should no longer carry the files")
	assert.Equal(t, files, shared["file"], "the shared files must stay in place")
}
