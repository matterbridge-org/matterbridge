package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

const testPhoto = "a.jpg"

func namedFiles(names ...string) []config.FileInfo {
	files := make([]config.FileInfo, 0, len(names))
	for _, name := range names {
		files = append(files, config.FileInfo{Name: name, Data: &[]byte{}})
	}

	return files
}

func TestUploadKinds(t *testing.T) {
	tests := map[string]struct {
		names []string
		want  []uploadKind
	}{
		"a photo":                   {[]string{"a.JPG"}, []uploadKind{uploadPhoto}},
		"photos and videos mix":     {[]string{"a.png", "b.mp4"}, []uploadKind{uploadPhoto, uploadVideo}},
		"audio files group":         {[]string{"a.mp3", "b.ogg"}, []uploadKind{uploadAudio, uploadAudio}},
		"a document":                {[]string{"a.pdf"}, []uploadKind{uploadDocument}},
		"photo and audio: files":    {[]string{testPhoto, "b.mp3"}, []uploadKind{uploadDocument, uploadDocument}},
		"photo and document: files": {[]string{testPhoto, "b.pdf"}, []uploadKind{uploadDocument, uploadDocument}},
		"audio and document: files": {[]string{"a.flac", "b.zip"}, []uploadKind{uploadDocument, uploadDocument}},
	}

	for name, tc := range tests {
		assert.Equalf(t, tc.want, uploadKinds(namedFiles(tc.names...)), "case '%s' failed", name)
	}
}

func TestMimeType(t *testing.T) {
	assert.Equal(t, "audio/ogg", mimeType("voice.OPUS"), "media types come from the bridge's own table")
	assert.Equal(t, "application/pdf", mimeType("a.pdf"), "others from Go's table, without parameters")
	assert.Equal(t, mimeDefault, mimeType("README"), "no extension")
}

func TestInputMedia(t *testing.T) {
	var file tg.InputFile

	assert.Equal(t, &tg.InputMediaUploadedPhoto{File: &file}, inputMedia(&file, testPhoto, uploadPhoto))

	for _, tc := range []struct {
		name      string
		kind      uploadKind
		attribute tg.DocumentAttributeClass
		forceFile bool
	}{
		{"a.mp4", uploadVideo, &tg.DocumentAttributeVideo{SupportsStreaming: true}, false},
		{"a.mp3", uploadAudio, &tg.DocumentAttributeAudio{}, false},
		{testPhoto, uploadDocument, nil, true},
	} {
		media, ok := inputMedia(&file, tc.name, tc.kind).(*tg.InputMediaUploadedDocument)
		if !assert.Truef(t, ok, "%s is sent as a document", tc.name) {
			continue
		}

		assert.Equal(t, mimeType(tc.name), media.MimeType)
		assert.Equal(t, tc.forceFile, media.ForceFile, "only documents are kept as files")
		assert.Contains(t, media.Attributes, &tg.DocumentAttributeFilename{FileName: tc.name})

		if tc.attribute != nil {
			assert.Contains(t, media.Attributes, tc.attribute)
		}
	}
}

func TestMessageFiles(t *testing.T) {
	msg := config.Message{Extra: map[string][]any{"file": {
		config.FileInfo{Name: testPhoto, Data: &[]byte{1}}, config.FileInfo{Name: "link.jpg", URL: "https://example.org"},
		"not a file",
	}}}

	files := newTestBridge("").messageFiles(&msg)
	if assert.Len(t, files, 1, "only files with data are sent") {
		assert.Equal(t, testPhoto, files[0].Name)
	}
}

func TestTextInComments(t *testing.T) {
	files := []config.FileInfo{{Name: testPhoto, Comment: ""}, {Name: "b.jpg", Comment: "hello"}}

	assert.True(t, textInComments(&config.Message{Text: "hello"}, files), "a caption carries the text")
	assert.False(t, textInComments(&config.Message{Text: "other"}, files), "the text goes on its own")
}

func TestCaption(t *testing.T) {
	b := newTestBridge("MessageFormat=\"HTML\"")
	msg := config.Message{Username: "joe: ", Channel: "-1001"}

	var item albumItem

	b.caption(t.Context(), &msg, config.FileInfo{Name: testPhoto, Comment: "**hi**"}, uploadPhoto, &item, 0)
	assert.Equal(t, "joe: hi", item.message, "the comment is formatted after the sender's name")
	assert.Len(t, item.entities, 1)

	item = albumItem{}
	b.caption(t.Context(), &msg, config.FileInfo{Name: "song.mp3"}, uploadAudio, &item, 0)
	assert.Equal(t, "song.mp3", item.message, "audio in an audio album is captioned with its name")
	assert.Nil(t, item.entities)
}

func TestSentMedia(t *testing.T) {
	media, err := sentMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1, AccessHash: 2}})
	if assert.NoError(t, err) {
		assert.Equal(t, &tg.InputMediaPhoto{ID: &tg.InputPhoto{ID: 1, AccessHash: 2}}, media)
	}

	media, err = sentMedia(&tg.MessageMediaDocument{Document: &tg.Document{ID: 3, AccessHash: 4}})
	if assert.NoError(t, err) {
		assert.Equal(t, &tg.InputMediaDocument{ID: &tg.InputDocument{ID: 3, AccessHash: 4}}, media)
	}

	_, err = sentMedia(&tg.MessageMediaGeo{})
	assert.ErrorIs(t, err, errUnexpectedMedia)
}

func TestFirstMessageID(t *testing.T) {
	u := &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateNewChannelMessage{Message: &tg.Message{ID: 41}},
		&tg.UpdateMessageID{ID: 41, RandomID: 7},
		&tg.UpdateMessageID{ID: 40, RandomID: 6},
	}}

	id, err := firstMessageID(u, 6)
	if assert.NoError(t, err) {
		assert.Equal(t, "40", id, "the message sent with the first file's random ID")
	}

	id, err = firstMessageID(&tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateNewChannelMessage{Message: &tg.Message{ID: 42}},
	}}, 6)
	if assert.NoError(t, err) {
		assert.Equal(t, "42", id, "without the random ID, the first new message")
	}
}
