package app

import (
	"os"
	"testing"

	"github.com/caelis-labs/caelis-bot/internal/bot"
	"github.com/caelis-labs/caelis-bot/internal/testutil"
)

func TestMain(m *testing.M) {
	if path := os.Getenv("CAELIS_BOT_PROMOTION_FIXTURE"); path != "" && len(os.Args) >= 2 && os.Args[1] == "acp" {
		if err := runCatalogAgentFixture(os.Stdin, os.Stdout, path); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 3 && os.Args[1] == "--catalog-agent-fixture" {
		if runCatalogAgentFixture(os.Stdin, os.Stdout, os.Args[2]) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--worker-permission-fixture" {
		if runWorkerPermissionFixture(os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--bot-tools" {
		if bot.RunStdioArgs(os.Args[2:], os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv("BOT_UPGRADE_CLI_FIXTURE") == "1" {
		os.Exit(runUpgradeCLIFixture())
	}
	os.Exit(runIsolated(func() int { return testutil.RunStateIOTrace(m, "app") }))
}
