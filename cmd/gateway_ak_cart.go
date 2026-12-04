package cmd

import (
	"log/slog"
	"os"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/tools"
)

// A&K Tower cart read access. Both must be set for the ak_cart tool to be
// registered; without them the agent simply has no such tool.
const (
	AKCartBaseURLEnv = "GOCLAW_AK_CART_BASE_URL"
	AKCartAPIKeyEnv  = "GOCLAW_AK_CART_API_KEY"
)

// newAKCartTool builds the cart tool, or nil when this gateway is not
// connected to the cart.
func newAKCartTool() *tools.AKCartTool {
	base := strings.TrimSpace(os.Getenv(AKCartBaseURLEnv))
	key := strings.TrimSpace(os.Getenv(AKCartAPIKeyEnv))
	if base == "" || key == "" {
		return nil
	}
	if !antcrm.SafeBaseURL(base) {
		// Refused rather than warned about: every call would carry the API
		// key over a connection anybody on the path can read.
		slog.Error("security.ak_cart.unsafe_base_url",
			"reason", "the cart base URL must be https (http is allowed only to localhost); the ak_cart tool is off")
		return nil
	}
	return tools.NewAKCartTool(base, key)
}

// newAKGiaTool builds the customer-facing price tool from the same cart
// settings as ak_cart, or nil when the cart is not connected.
func newAKGiaTool(workspace string) *tools.AKGiaTool {
	base := strings.TrimSpace(os.Getenv(AKCartBaseURLEnv))
	key := strings.TrimSpace(os.Getenv(AKCartAPIKeyEnv))
	if base == "" || key == "" || !antcrm.SafeBaseURL(base) {
		return nil
	}
	return tools.NewAKGiaTool(base, key, workspace)
}
