//go:build !notelegrammt

package bridgemap

import (
	btelegrammt "github.com/matterbridge-org/matterbridge/bridge/telegrammt"
)

func init() { //nolint:gochecknoinits
	FullMap["telegrammt"] = btelegrammt.New
	ReactionSupport["telegrammt"] = struct{}{}
}
