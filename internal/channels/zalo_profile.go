package channels

import "context"

// ZaloProfile is what Zalo shows about the account registered to a phone
// number, as seen from the bot's own account.
type ZaloProfile struct {
	AccountID string // uid — relative to the bot's account, never sent on
	GlobalID  string // the same from every Zalo account
	Name      string
	AvatarURL string
	Gender    string // male | female | ""
	BirthDate string // YYYY-MM-DD, when public and complete
	BirthYear int
}

// ZaloProfileProvider is implemented by channels that can look a phone
// number up on their own Zalo account. A nil profile with a nil error means
// Zalo shows no account for the number.
type ZaloProfileProvider interface {
	LookupZaloProfile(ctx context.Context, phone string) (*ZaloProfile, error)
}
