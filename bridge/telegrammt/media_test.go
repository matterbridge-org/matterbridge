package btelegrammt

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

func withMedia(media tg.MessageMediaClass, caption string) *tg.Message {
	m := testMessage(&tg.PeerChat{ChatID: testChatID}, &tg.PeerUser{UserID: testUserID}, caption)
	m.Media = media

	return m
}

func testDocument(mime string, attributes ...tg.DocumentAttributeClass) *tg.MessageMediaDocument {
	return &tg.MessageMediaDocument{Document: &tg.Document{
		ID: 77, AccessHash: 1, Size: 2048, MimeType: mime, Attributes: attributes,
	}}
}

func TestMessageFile(t *testing.T) {
	photo := withMedia(&tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 55, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "m", W: 320, H: 240, Size: 100},
		&tg.PhotoSizeProgressive{Type: "y", W: 1280, H: 960, Sizes: []int{500, 900}},
		&tg.PhotoSize{Type: "x", W: 800, H: 600, Size: 300},
	}}}, "")

	file, ok := messageFile(photo)
	if assert.True(t, ok, "a photo has a file") {
		assert.Equal(t, "55.jpg", file.name)
		assert.Equal(t, int64(900), file.size, "the largest size, at its full quality")
		assert.Equal(t, &tg.InputPhotoFileLocation{ID: 55, ThumbSize: "y"}, file.location)
	}

	_, ok = messageFile(withMedia(&tg.MessageMediaGeo{}, ""))
	assert.False(t, ok, "a location has no file")

	_, ok = messageFile(testMessage(&tg.PeerChat{ChatID: testChatID}, nil, "hi"))
	assert.False(t, ok, "a text message has no file")
}

func TestDocumentNames(t *testing.T) {
	tests := map[string]struct {
		media *tg.MessageMediaDocument
		want  string
	}{
		"its file name": {testDocument("application/pdf",
			&tg.DocumentAttributeFilename{FileName: "report.pdf"}), "report.pdf"},
		"no file name: the ID with the type's extension": {testDocument("video/mp4"), "77.mp4"},
		"an unknown type without a name":                 {testDocument("application/x-unknown"), "77"},
		"a voice message": {testDocument("audio/ogg",
			&tg.DocumentAttributeAudio{Voice: true}), "77.ogg"},
		"an .oga song goes out as .ogg": {testDocument("audio/ogg",
			&tg.DocumentAttributeAudio{}, &tg.DocumentAttributeFilename{FileName: "song.oga"}), "song.ogg"},
		"a sticker": {testDocument(mimeWebP,
			&tg.DocumentAttributeSticker{}, &tg.DocumentAttributeFilename{FileName: "sticker.webp"}), "77.webp"},
		"an animated sticker": {testDocument(mimeTgs, &tg.DocumentAttributeSticker{}), "77.tgs"},
		"a video sticker":     {testDocument("video/webm", &tg.DocumentAttributeSticker{}), "77.webm"},
	}

	for name, tc := range tests {
		file, ok := messageFile(withMedia(tc.media, ""))
		if assert.Truef(t, ok, "case '%s' failed", name) {
			assert.Equalf(t, tc.want, file.name, "case '%s' failed", name)
			assert.Equalf(t, int64(2048), file.size, "case '%s' failed", name)
		}
	}
}

func TestToRemoteFiles(t *testing.T) {
	b := newTestBridge("")

	_, ok := b.toRemote(testEntities(), withMedia(testDocument(mimePNG), ""))
	assert.True(t, ok, "a file without a caption is bridged")

	_, ok = b.toRemote(testEntities(), withMedia(&tg.MessageMediaGeo{}, ""))
	assert.False(t, ok, "media without a file or text isn't bridged")
}

func TestAttachFileTooLarge(t *testing.T) {
	b := newTestBridge("")
	b.General = &config.Protocol{MediaDownloadSize: 1024}

	rmsg, ok := b.toRemote(testEntities(), withMedia(testDocument("application/pdf"), "caption"))
	if !assert.True(t, ok) {
		return
	}

	b.attachFile(t.Context(), withMedia(testDocument("application/pdf"), "caption"), &rmsg)

	assert.Equal(t, "caption", rmsg.Text, "the caption still goes out")
	assert.Equal(t, config.EventFileFailureSize, rmsg.Event)
	assert.Equal(t, []any{config.FileInfo{Name: "77", Comment: "caption", Size: 2048}},
		rmsg.Extra[config.EventFileFailureSize])
}

func TestContentHashFile(t *testing.T) {
	rmsg := config.Message{Text: "caption"}
	first := withMedia(testDocument(mimePNG), "caption")

	replaced := testDocument(mimePNG)
	replaced.Document = &tg.Document{ID: 78, MimeType: mimePNG}
	other := withMedia(replaced, "caption")

	assert.Equal(t, contentHash(rmsg, first), contentHash(rmsg, withMedia(testDocument(mimePNG), "caption")),
		"the same file and caption")
	assert.NotEqual(t, contentHash(rmsg, first), contentHash(rmsg, other), "a replaced file is an edit")
}

func TestConvertStickerNames(t *testing.T) {
	data := []byte("not converted")

	animated := mediaFile{name: "77.tgs", mime: mimeTgs}
	assert.Equal(t, "77.tgs", newTestBridge("").convertSticker(animated, &data),
		"without MediaConvertTgs an animated sticker keeps its name")

	static := mediaFile{name: "77.webp", mime: mimeWebP}
	assert.Equal(t, "77.webp", newTestBridge("").convertSticker(static, &data),
		"without MediaConvertWebPToPNG a sticker stays WebP")
}
