//go:build !race

package weixin

import (
	"os"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/textchannel"
)

// The real compiler and delivery integration runs with the production
// watchdog. Interpreter instrumentation can consume that wall-clock budget.
func TestBundledA2UICardsUseOriginalWeixinTextAndQuota(t *testing.T) {
	const assets = "../../frontend/dist"
	if _, err := os.Stat(assets + "/a2ui-channel.js"); err != nil {
		t.Skip("build frontend assets first")
	}
	testA2UICardsUseOriginalWeixinTextAndQuota(t, textchannel.NewCardProjector(os.DirFS(assets)))
}

func TestBundledA2UISameTurnScheduledProgressAndStatusCardFinalMergeInOrder(t *testing.T) {
	const assets = "../../frontend/dist"
	if _, err := os.Stat(assets + "/a2ui-channel.js"); err != nil {
		t.Skip("build frontend assets first")
	}
	testSameTurnScheduledProgressAndInlineStatusCardFinal(t, textchannel.NewCardProjector(os.DirFS(assets)))
}
