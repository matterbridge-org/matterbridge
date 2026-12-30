package bslack

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/slack-go/slack"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The message event of a file we upload usually arrives while
// files.completeUploadExternal is still running: by then the file ID must be
// cached, or our own upload is relayed back to the other bridges.
func TestUploadFileCachesIDBeforeShare(t *testing.T) {
	const fileID, channelID, parentTS, shareTS = "F0TEST", "C0TEST", "1700000000.000100", "1700000001.000200"

	logger := logrus.New()
	logger.SetOutput(io.Discard)
	b := newBridge(&bridge.Config{Bridge: &bridge.Bridge{Log: logrus.NewEntry(logger)}})

	var (
		skippedAtShare bool
		completeForm   map[string]string
	)

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()

	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/files.getUploadURLExternal", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"ok": true, "upload_url": srv.URL + "/upload", "file_id": fileID})
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/files.completeUploadExternal", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		completeForm = map[string]string{
			"channel_id": r.Form.Get("channel_id"), "thread_ts": r.Form.Get("thread_ts"),
			"initial_comment": r.Form.Get("initial_comment"),
		}

		// The share event, as it arrives during this call. Slack may have
		// changed the name, so only the ID can match.
		share := &slack.Msg{Text: "File from alice", ThreadTimestamp: parentTS,
			Files: []slack.File{{ID: fileID, Name: "renamed by slack.png"}}}
		skippedAtShare = b.skipMessageEvent(share, &slack.Msg{})

		reply(w, map[string]any{"ok": true, "files": []map[string]string{{"id": fileID, "title": "a.png"}}})
	})
	mux.HandleFunc("/files.info", func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]any{"ok": true, "file": map[string]any{
			"id": fileID, "shares": map[string]any{"public": map[string]any{channelID: []map[string]string{{"ts": shareTS}}}},
		}})
	})

	b.sc = slack.New("xoxb-test", slack.OptionAPIURL(srv.URL+"/"))

	data := []byte("not really a png")
	msg := &config.Message{Username: "alice", ParentID: parentTS, Extra: map[string][]any{
		"file": {config.FileInfo{Name: "a.png", Data: &data}},
	}}

	id, err := b.uploadFile(msg, channelID)
	require.NoError(t, err)

	assert.True(t, skippedAtShare, "the share event of our upload must be skipped")
	assert.Equal(t, shareTS, id)
	assert.Equal(t, map[string]string{"channel_id": channelID, "thread_ts": parentTS, "initial_comment": "File from alice"},
		completeForm)

	// a file of someone else is still relayed
	other := &slack.Msg{Text: "hi", Files: []slack.File{{ID: "F0OTHER", Name: "other.png"}}}
	assert.False(t, b.skipMessageEvent(other, &slack.Msg{}))
}
