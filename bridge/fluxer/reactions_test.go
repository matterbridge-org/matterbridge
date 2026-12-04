package bfluxer

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/assert"
)

func TestSendReaction(t *testing.T) {
	var got []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.EscapedPath())

		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	var b Bfluxer

	b.rest.Auth = "token"
	b.rest.BaseURL, _ = url.Parse(server.URL)

	var msg config.Message

	msg.ID, msg.Text = "200", "❤"

	msg.Event = config.EventReactionAdd
	assert.NoError(t, b.sendReaction(&msg, 100))

	msg.Event = config.EventReactionRemove
	assert.NoError(t, b.sendReaction(&msg, 100))

	// The emoji is sent fully qualified, with its variation selector.
	assert.Equal(t, []string{
		"PUT /v1/channels/100/messages/200/reactions/%E2%9D%A4%EF%B8%8F/@me",
		"DELETE /v1/channels/100/messages/200/reactions/%E2%9D%A4%EF%B8%8F/@me",
	}, got)

	msg.ID = "not a number"
	assert.Error(t, b.sendReaction(&msg, 100), "message IDs must be numbers")
}
