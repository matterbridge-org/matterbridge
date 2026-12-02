package btelegrammt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/bridge/helper"
)

const (
	cfgMediaConvertTgs     = "MediaConvertTgs"
	cfgMediaConvertWebPPNG = "MediaConvertWebPToPNG"
	cfgUseInsecureURL      = "UseInsecureURL"

	mimeTgs  = "application/x-tgsticker"
	mimeWebP = "image/webp"
	mimePNG  = "image/png"
	mimeJPEG = "image/jpeg"
	mimeOgg  = "audio/ogg"
	mimeMP4  = "video/mp4"
)

// mediaExtensions gives a file name to documents sent without one.
var mediaExtensions = map[string]string{
	mimeJPEG: ".jpg", mimePNG: ".png", "image/gif": ".gif", mimeWebP: ".webp",
	mimeMP4: ".mp4", "video/webm": ".webm", "audio/mpeg": ".mp3", mimeOgg: ".ogg",
	"audio/mp4": ".m4a", "audio/flac": ".flac", mimeTgs: ".tgs",
}

// mediaFile is a file attached to a Telegram message.
type mediaFile struct {
	id       int64
	name     string
	size     int64
	mime     string
	location tg.InputFileLocationClass
}

// messageFile returns the file of a message: a photo, its largest size, or a document,
// such as a video, voice message, sticker or any other file. Other media, such as polls,
// locations and link previews, carry no file.
func messageFile(m *tg.Message) (mediaFile, bool) {
	switch media := m.Media.(type) {
	case *tg.MessageMediaPhoto:
		if photo, ok := media.Photo.(*tg.Photo); ok {
			return photoFile(photo)
		}
	case *tg.MessageMediaDocument:
		if document, ok := media.Document.(*tg.Document); ok {
			return documentFile(document), true
		}
	}

	return mediaFile{}, false
}

func photoFile(photo *tg.Photo) (mediaFile, bool) {
	var (
		best      string
		bestArea  int
		bestBytes int
	)

	for _, size := range photo.Sizes {
		switch s := size.(type) {
		case *tg.PhotoSize:
			if s.W*s.H > bestArea {
				best, bestArea, bestBytes = s.Type, s.W*s.H, s.Size
			}
		case *tg.PhotoSizeProgressive:
			if s.W*s.H > bestArea && len(s.Sizes) > 0 {
				best, bestArea, bestBytes = s.Type, s.W*s.H, s.Sizes[len(s.Sizes)-1]
			}
		}
	}

	if best == "" {
		return mediaFile{}, false
	}

	return mediaFile{
		id: photo.ID, name: strconv.FormatInt(photo.ID, 10) + ".jpg", size: int64(bestBytes), mime: mimeJPEG,
		location: &tg.InputPhotoFileLocation{
			ID: photo.ID, AccessHash: photo.AccessHash, FileReference: photo.FileReference, ThumbSize: best,
		},
	}, true
}

func documentFile(document *tg.Document) mediaFile {
	file := mediaFile{
		id: document.ID, size: document.Size, mime: document.MimeType,
		location: &tg.InputDocumentFileLocation{
			ID: document.ID, AccessHash: document.AccessHash, FileReference: document.FileReference,
		},
	}

	id := strconv.FormatInt(document.ID, 10)

	var (
		fileName         string
		isSticker, isOgg bool
		isAudio          bool
	)

	for _, attribute := range document.Attributes {
		switch a := attribute.(type) {
		case *tg.DocumentAttributeFilename:
			fileName = a.FileName
		case *tg.DocumentAttributeSticker:
			isSticker = true
		case *tg.DocumentAttributeAudio:
			isAudio, isOgg = true, a.Voice
		}
	}

	switch {
	case isSticker:
		file.name = id + mediaExtensions[document.MimeType]
	case isOgg:
		file.name = id + ".ogg"
	case fileName != "":
		file.name = fileName
	default:
		file.name = id + mediaExtensions[document.MimeType]
	}

	// As the Bot API bridge: an .oga audio file goes out as .ogg (42wim/matterbridge#906).
	if isAudio && strings.HasSuffix(file.name, ".oga") {
		file.name = strings.TrimSuffix(file.name, ".oga") + ".ogg"
	}

	return file
}

// attachFile downloads the file of a message into rmsg. The caption stays the text and is
// also the file's comment: bridges that send the text on its own skip a comment repeating
// it (config.Message.FileComment), and the others send the comment with the file. A file
// over MediaDownloadSize or on MediaDownloadBlackList isn't downloaded, and the caption
// still goes out; HandleDownloadSize tells the gateway about a file that is too large.
func (b *Btelegrammt) attachFile(ctx context.Context, m *tg.Message, rmsg *config.Message) {
	file, ok := messageFile(m)
	if !ok {
		return
	}

	err := helper.HandleDownloadSize(b.Log, rmsg, file.name, file.size, b.General)
	if err != nil {
		b.Log.Errorf("download failed: %s", err)

		return
	}

	data, err := b.download(ctx, file.location)
	if err != nil {
		b.Log.Errorf("download of %s failed: %s", file.name, err)

		return
	}

	name := b.convertSticker(file, &data)

	helper.HandleDownloadData(b.Log, rmsg, name, rmsg.Text, "", &data, b.General)
}

func (b *Btelegrammt) download(ctx context.Context, location tg.InputFileLocationClass) ([]byte, error) {
	var buf bytes.Buffer

	_, err := downloader.NewDownloader().Download(b.client.API(), location).Stream(ctx, &buf)
	if err != nil {
		return nil, fmt.Errorf("downloading: %w", err)
	}

	return buf.Bytes(), nil
}

// convertSticker converts animated stickers as MediaConvertTgs asks and WebP stickers to
// PNG if MediaConvertWebPToPNG is set, and returns the file's name for the result.
func (b *Btelegrammt) convertSticker(file mediaFile, data *[]byte) string {
	switch {
	case file.mime == mimeTgs:
		format := b.GetString(cfgMediaConvertTgs)
		if !helper.SupportsFormat(format) {
			return file.name
		}

		err := helper.ConvertTgsToX(data, format, b.Log)
		if err != nil {
			b.Log.Errorf("conversion failed: %v", err)

			return file.name
		}

		return strings.TrimSuffix(file.name, ".tgs") + "." + format
	case file.mime == mimeWebP && b.GetBool(cfgMediaConvertWebPPNG):
		err := helper.ConvertWebPToPNG(data)
		if err != nil {
			b.Log.Errorf("conversion failed: %v", err)

			return file.name
		}

		return strings.TrimSuffix(file.name, ".webp") + ".png"
	default:
		return file.name
	}
}

// checkMediaSettings reports settings this bridge can't honour, and refuses a tgs
// conversion the converter can't do, as the Bot API bridge did at start.
func (b *Btelegrammt) checkMediaSettings() error {
	if b.GetBool(cfgUseInsecureURL) {
		b.Log.Warnf("%s has no effect over MTProto, which has no file links: files are downloaded", cfgUseInsecureURL)
	}

	format := b.GetString(cfgMediaConvertTgs)
	if format == "" {
		return nil
	}

	err := helper.CanConvertTgsToX()
	if err != nil {
		return fmt.Errorf("%s is %q, but %s does not appear to work: %w", cfgMediaConvertTgs, format,
			helper.LottieBackend(), err)
	}

	if !helper.SupportsFormat(format) {
		return fmt.Errorf("%w: %s is %q, which %s doesn't support", errBadSetting, cfgMediaConvertTgs, format,
			helper.LottieBackend())
	}

	return nil
}

// fileHash identifies the file of a message, for telling real edits from reactions.
func fileHash(m *tg.Message) [sha256.Size]byte {
	file, ok := messageFile(m)
	if !ok {
		return [sha256.Size]byte{}
	}

	return sha256.Sum256([]byte(strconv.FormatInt(file.id, 10)))
}
