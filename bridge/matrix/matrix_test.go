package bmatrix

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	mautrix "maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestPlainUsername(t *testing.T) {
	uut := newMatrixUsername("MyUser")

	assert.Equal(t, "MyUser", uut.formatted)
	assert.Equal(t, "MyUser", uut.plain)
}

func TestHTMLUsername(t *testing.T) {
	uut := newMatrixUsername("<b>MyUser</b>")

	assert.Equal(t, "<b>MyUser</b>", uut.formatted)
	assert.Equal(t, "MyUser", uut.plain)
}

func TestFancyUsername(t *testing.T) {
	uut := newMatrixUsername("<MyUser>")

	assert.Equal(t, "&lt;MyUser&gt;", uut.formatted)
	assert.Equal(t, "<MyUser>", uut.plain)
}

func newStickerTestBridge(t *testing.T, server string, useMSC4144 bool) *Bmatrix {
	t.Helper()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	cfgStr := "[matrix.test]\nServer=\"" + server + "\"\n"
	if useMSC4144 {
		cfgStr += "UseMSC4144=true\n"
	}

	br := bridge.New(&config.Bridge{Account: "matrix.test"})
	br.Log = logrus.NewEntry(logger)
	br.Config = config.NewConfigFromString(logger, []byte(cfgStr))
	br.General = &config.Protocol{MediaDownloadSize: 1 << 20}

	br.HttpClient = http.DefaultClient

	b := New(&bridge.Config{Bridge: br}).(*Bmatrix)
	br.Bridger = b

	mc, err := mautrix.NewClient(server, "@bot:example.org", "token")
	require.NoError(t, err)

	b.mc = mc

	return b
}

func testPNG(t *testing.T) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3))))

	return buf.Bytes()
}

func TestSendSticker(t *testing.T) {
	for _, msc4144 := range []bool{false, true} {
		var gotPath string
		var gotBody map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			_, _ = w.Write([]byte(`{"event_id":"$ev"}`))
		}))

		b := newStickerTestBridge(t, srv.URL, msc4144)
		data := testPNG(t)
		fi := &config.FileInfo{Name: "cat.png", Data: &data, Sticker: true}
		uri, err := id.ParseContentURI("mxc://example.org/abc")
		require.NoError(t, err)

		b.sendSticker(&config.Message{Username: "nick", UserID: "u1"}, "!room:example.org", fi, uri, "image/png", newMatrixUsername("nick"))
		srv.Close()

		assert.Contains(t, gotPath, "/send/m.sticker/", "msc4144=%v", msc4144)
		assert.Equal(t, "mxc://example.org/abc", gotBody["url"])
		assert.Nil(t, gotBody["msgtype"])

		info, ok := gotBody["info"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "image/png", info["mimetype"])
		assert.EqualValues(t, 4, info["w"])
		assert.EqualValues(t, 3, info["h"])
		assert.EqualValues(t, len(data), info["size"])

		if msc4144 {
			assert.NotNil(t, gotBody["com.beeper.per_message_profile"])
			assert.Contains(t, gotBody["body"], "nick: cat.png")
		} else {
			assert.Nil(t, gotBody["com.beeper.per_message_profile"])
			assert.Equal(t, "cat.png", gotBody["body"])
		}
	}
}

func TestStickerEventIsDownloadedAsStickerFile(t *testing.T) {
	data := testPNG(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	b := newStickerTestBridge(t, srv.URL, false)

	// m.sticker content has no msgtype
	raw := []byte(`{"body":"Waving cat","url":"mxc://example.org/abc","info":{"mimetype":"image/png","w":4,"h":3}}`)
	ev := &event.Event{Type: event.EventSticker}
	require.NoError(t, ev.Content.UnmarshalJSON(raw))
	require.NoError(t, ev.Content.ParseRaw(ev.Type))

	rmsg := config.Message{}
	require.NoError(t, b.handleDownloadFile(&rmsg, ev.Content, true))
	require.Len(t, rmsg.Extra["file"], 1)

	fi, ok := rmsg.Extra["file"][0].(config.FileInfo)
	require.True(t, ok)
	assert.True(t, fi.Sticker)
	assert.Equal(t, "Waving cat.png", fi.Name)
	assert.Equal(t, "Waving cat", fi.Comment)

	// An image message is still not a sticker, and still needs a msgtype
	rmsg = config.Message{}
	require.Error(t, b.handleDownloadFile(&rmsg, ev.Content, false))
}

const (
	testPhotoJpg = "photo.jpg"
	testImgJpg   = "IMG_1.jpg"
	testPhoto    = "photo"
)

func TestAttachmentNameAndCaption(t *testing.T) {
	tests := []struct {
		name, body, filename, wantName, wantCaption string
	}{
		{"old style filename in body", testPhotoJpg, "", testPhotoJpg, testPhotoJpg},
		{"MSC2530 caption", "Look at this. Isn't it nice", testImgJpg, testImgJpg, "Look at this. Isn't it nice"},
		{"MSC2530 filename same as body", testImgJpg, testImgJpg, testImgJpg, ""},
		{"caption with sentence end and no filename", "Hello there. How are you", "", genericAttachmentName, "Hello there. How are you"},
		{"multi-line caption without filename", "line1\nline2", "", genericAttachmentName, "line1\nline2"},
		{"path in filename", "cap", "../../etc/x.png", "x.png", "cap"},
		{"plain name without extension", testPhoto, "", testPhoto, testPhoto},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name, caption := attachmentNameAndCaption(tc.body, tc.filename)
			assert.Equal(t, tc.wantName, name)
			assert.Equal(t, tc.wantCaption, caption)
		})
	}
}
