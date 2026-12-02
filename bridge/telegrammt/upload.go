package btelegrammt

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/gotd/td/crypto"
	"github.com/gotd/td/telegram/message/unpack"
	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

const (
	// captionLimit is the longest caption Telegram takes, in UTF-16 code units of the text
	// once its formatting is parsed (Bot API: "0-1024 characters after entities parsing").
	captionLimit = 1024

	// albumLimit is the most files one album takes (core.telegram.org/api/files).
	albumLimit = 10

	mimeDefault = "application/octet-stream"
)

var errUnexpectedMedia = errors.New("unexpected media")

// uploadKind is how a file is sent to Telegram.
type uploadKind int

const (
	uploadDocument uploadKind = iota
	uploadPhoto
	uploadVideo
	uploadAudio
)

// uploadMIMETypes are the files sent as photos, videos and audio, as the Bot API bridge
// sent them, with their types, which Go's own table lacks or Telegram needs to play them.
var uploadMIMETypes = map[string]string{
	".jpg": mimeJPEG, ".jpe": mimeJPEG, ".jpeg": mimeJPEG, ".png": mimePNG,
	".mp4": mimeMP4, ".m4v": mimeMP4, ".mp3": "audio/mpeg", ".oga": mimeOgg,
	".ogg": mimeOgg, ".opus": mimeOgg, ".flac": "audio/flac",
}

// albumItem is a file ready to send, with its caption.
type albumItem struct {
	media    tg.InputMediaClass
	message  string
	entities []tg.MessageEntityClass
}

// kindOf returns how a file is sent by its extension.
func kindOf(name string) uploadKind {
	mimeType, ok := uploadMIMETypes[strings.ToLower(filepath.Ext(name))]

	switch media, _, _ := strings.Cut(mimeType, "/"); {
	case !ok:
		return uploadDocument
	case media == "image":
		return uploadPhoto
	case media == "video":
		return uploadVideo
	default:
		return uploadAudio
	}
}

// uploadKinds returns how each file of a message is sent. Telegram groups documents and
// audio files only with their own type, and photos with videos, so files that can't share
// an album as what they are all go as documents, as the Bot API bridge did.
func uploadKinds(files []config.FileInfo) []uploadKind {
	kinds := make([]uploadKind, len(files))
	visual, audio := false, false

	for i, fi := range files {
		kinds[i] = kindOf(fi.Name)

		switch kinds[i] {
		case uploadPhoto, uploadVideo:
			visual = true
		case uploadAudio:
			audio = true
		case uploadDocument:
			visual, audio = true, true
		}
	}

	if visual && audio {
		for i := range kinds {
			kinds[i] = uploadDocument
		}
	}

	return kinds
}

func mimeType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if t, ok := uploadMIMETypes[ext]; ok {
		return t
	}

	t, _, err := mime.ParseMediaType(mime.TypeByExtension(ext))
	if err != nil {
		return mimeDefault
	}

	return t
}

// inputMedia describes an uploaded file to Telegram as the kind it's sent as.
func inputMedia(file tg.InputFileClass, name string, kind uploadKind) tg.InputMediaClass {
	if kind == uploadPhoto {
		return &tg.InputMediaUploadedPhoto{File: file}
	}

	media := &tg.InputMediaUploadedDocument{
		File: file, MimeType: mimeType(name),
		Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: name}},
	}

	switch kind {
	case uploadVideo:
		media.Attributes = append(media.Attributes, &tg.DocumentAttributeVideo{SupportsStreaming: true})
	case uploadAudio:
		media.Attributes = append(media.Attributes, &tg.DocumentAttributeAudio{})
	case uploadDocument, uploadPhoto:
		// The Bot API bridge sent every file in a media group, where the Bot API turns off
		// content type detection for documents, so a document stays a file.
		media.ForceFile = true
	}

	return media
}

// messageFiles returns the files of a message that carry their data.
func (b *Btelegrammt) messageFiles(msg *config.Message) []config.FileInfo {
	files := make([]config.FileInfo, 0, len(msg.Extra["file"]))

	for _, f := range msg.Extra["file"] {
		fi, ok := f.(config.FileInfo)
		if !ok {
			continue
		}

		if fi.Data == nil {
			b.Log.Warnf("Not sending file %s to %s: it has no data", fi.Name, msg.Channel)

			continue
		}

		files = append(files, fi)
	}

	return files
}

// textInComments reports whether a file comment repeats the text of a message, which
// bridges set for the bridges that only send the comments of a message with files.
func textInComments(msg *config.Message, files []config.FileInfo) bool {
	return slices.ContainsFunc(files, func(fi config.FileInfo) bool { return fi.Comment == msg.Text })
}

// sendFiles sends the files of a message, with their comments as captions, in albums of
// at most albumLimit files, and returns the ID of the first file's message.
func (b *Btelegrammt) sendFiles(ctx context.Context, msg *config.Message, files []config.FileInfo, parent int) (string, error) {
	chat, topic, err := parseChannel(msg.Channel)
	if err != nil {
		return "", err
	}

	peer, err := b.peers.ResolveTDLibID(ctx, chat)
	if err != nil {
		return "", fmt.Errorf("finding chat %s: %w", msg.Channel, err)
	}

	upload := uploader.NewUploader(b.client.API())
	kinds := uploadKinds(files)
	items := make([]albumItem, 0, len(files))

	for i, fi := range files {
		file, err := upload.FromBytes(ctx, fi.Name, *fi.Data)
		if err != nil {
			return "", fmt.Errorf("uploading %s to %s: %w", fi.Name, msg.Channel, err)
		}

		item := albumItem{media: inputMedia(file, fi.Name, kinds[i]), message: "", entities: nil}
		b.caption(ctx, msg, fi, kinds[i], &item, parent)
		items = append(items, item)
	}

	var first string

	for group := range slices.Chunk(items, albumLimit) {
		id, err := b.sendAlbum(ctx, peer.InputPeer(), replyTo(topic, parent), group)
		if err != nil {
			return first, fmt.Errorf("sending files to %s: %w", msg.Channel, err)
		}

		if first == "" {
			first = id
		}
	}

	return first, nil
}

// caption gives a file its comment as caption, after the sender's name, as a message is
// formatted. As the Bot API bridge did, an audio file in an album of audio files is
// captioned with its name, and its comment, like one too long for a caption, is sent
// first as a message of its own.
func (b *Btelegrammt) caption(
	ctx context.Context, msg *config.Message, fi config.FileInfo, kind uploadKind, item *albumItem, parent int,
) {
	if kind == uploadAudio {
		item.message = fi.Name
	}

	if fi.Comment == "" {
		return
	}

	message, entities, err := b.formatText(msg.Username, fi.Comment)
	if err == nil && kind != uploadAudio && len(utf16.Encode([]rune(message))) <= captionLimit {
		item.message, item.entities = message, entities

		return
	}

	_, err = b.sendText(ctx, msg.Channel, msg.Username, fi.Comment, parent)
	if err != nil {
		b.Log.Errorf("Unable to send the comment of %s: %s", fi.Name, err)
	}
}

// sendAlbum sends files as one message each, grouped as an album, and returns the ID of
// the first. An album needs files uploaded to the chat first; a single file doesn't.
func (b *Btelegrammt) sendAlbum(
	ctx context.Context, peer tg.InputPeerClass, reply *tg.InputReplyToMessage, items []albumItem,
) (string, error) {
	if len(items) == 1 {
		return b.sendMedia(ctx, peer, reply, items[0])
	}

	multi := make([]tg.InputSingleMedia, 0, len(items))

	for _, item := range items {
		uploaded, err := b.client.API().MessagesUploadMedia(ctx, &tg.MessagesUploadMediaRequest{
			Peer: peer, Media: item.media,
		})
		if err != nil {
			return "", fmt.Errorf("uploading media: %w", err)
		}

		media, err := sentMedia(uploaded)
		if err != nil {
			return "", err
		}

		randomID, err := crypto.RandInt64(crypto.DefaultRand())
		if err != nil {
			return "", fmt.Errorf("random ID: %w", err)
		}

		multi = append(multi, tg.InputSingleMedia{
			Media: media, RandomID: randomID, Message: item.message, Entities: item.entities,
		})
	}

	var req tg.MessagesSendMultiMediaRequest

	req.Peer, req.MultiMedia = peer, multi
	if reply != nil {
		req.ReplyTo = reply
	}

	result, err := b.client.API().MessagesSendMultiMedia(ctx, &req)
	if err != nil {
		return "", fmt.Errorf("sending an album: %w", err)
	}

	return firstMessageID(result, multi[0].RandomID)
}

func (b *Btelegrammt) sendMedia(
	ctx context.Context, peer tg.InputPeerClass, reply *tg.InputReplyToMessage, item albumItem,
) (string, error) {
	var req tg.MessagesSendMediaRequest

	req.Peer, req.Media, req.Message, req.Entities = peer, item.media, item.message, item.entities
	if reply != nil {
		req.ReplyTo = reply
	}

	var err error

	req.RandomID, err = crypto.RandInt64(crypto.DefaultRand())
	if err != nil {
		return "", fmt.Errorf("random ID: %w", err)
	}

	id, err := unpack.MessageID(b.client.API().MessagesSendMedia(ctx, &req))
	if err != nil {
		return "", fmt.Errorf("sending a file: %w", err)
	}

	return strconv.Itoa(id), nil
}

// sentMedia turns a file uploaded to a chat into the media an album refers to it by.
func sentMedia(m tg.MessageMediaClass) (tg.InputMediaClass, error) {
	switch m := m.(type) {
	case *tg.MessageMediaPhoto:
		if photo, ok := m.Photo.AsNotEmpty(); ok {
			return &tg.InputMediaPhoto{ID: photo.AsInput()}, nil
		}
	case *tg.MessageMediaDocument:
		if document, ok := m.Document.AsNotEmpty(); ok {
			return &tg.InputMediaDocument{ID: document.AsInput()}, nil
		}
	}

	return nil, fmt.Errorf("%w: %T", errUnexpectedMedia, m)
}

// firstMessageID returns the ID Telegram gave the message sent with randomID.
func firstMessageID(u tg.UpdatesClass, randomID int64) (string, error) {
	var list []tg.UpdateClass

	switch u := u.(type) {
	case *tg.Updates:
		list = u.Updates
	case *tg.UpdatesCombined:
		list = u.Updates
	}

	for _, update := range list {
		if sent, ok := update.(*tg.UpdateMessageID); ok && sent.RandomID == randomID {
			return strconv.Itoa(sent.ID), nil
		}
	}

	id, err := unpack.MessageID(u, nil)
	if err != nil {
		return "", fmt.Errorf("reading the sent album: %w", err)
	}

	return strconv.Itoa(id), nil
}
