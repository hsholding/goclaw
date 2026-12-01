package gdrive

import (
	"context"
	"fmt"
	"strings"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Secret keys holding the Drive connection. They live in the encrypted
// config-secrets store, next to the other provider credentials.
const (
	SecretClientID     = "gdrive.client_id"
	SecretClientSecret = "gdrive.client_secret"
	SecretRefreshToken = "gdrive.refresh_token"
	// SecretAccount records which Google account was connected, so the
	// dashboard can show it without calling Drive.
	SecretAccount = "gdrive.account"
	// SecretFolderID is the parent folder new uploads go into. Optional.
	SecretFolderID = "gdrive.folder_id"
	// SecretDriveID names a Workspace Shared Drive. Only needed when the
	// credential is a service account.
	SecretDriveID = "gdrive.drive_id"
	// SecretServiceAccount holds a service-account key JSON, used for reading
	// files other people shared with the bot.
	SecretServiceAccount = "gdrive.service_account_json"
	// SecretPendingAuth holds the consent flow in progress. It is stored
	// rather than kept in memory so that restarting the gateway — which
	// happens on every deploy — does not strand a consent screen the person
	// has already opened.
	SecretPendingAuth = "gdrive.pending_auth"
	// SecretScopes records the scopes the connected account granted, as
	// Google returned them, so read access can be told apart from upload-only
	// without calling Google.
	SecretScopes = "gdrive.scopes"
)

// Settings is the stored Drive configuration.
type Settings struct {
	ClientID     string
	ClientSecret string
	RefreshToken string
	Account      string
	FolderID     string
	DriveID      string
	ServiceAcct  string
	Scopes       string
}

// CanReadAll reports whether the connected account granted read access to
// its Drive (not only to files the bot created).
func (s Settings) CanReadAll() bool {
	for sc := range strings.FieldsSeq(s.Scopes) {
		if sc == ScopeReadOnly || sc == "https://www.googleapis.com/auth/drive" {
			return true
		}
	}
	return false
}

// Connected reports whether a credential capable of uploading is stored.
func (s Settings) Connected() bool {
	return s.RefreshToken != "" || (s.ServiceAcct != "" && s.DriveID != "")
}

// LoadSettings reads the Drive configuration from the secrets store. Missing
// keys come back empty rather than as an error, so an unconfigured gateway
// simply reports "not connected".
func LoadSettings(ctx context.Context, secrets store.ConfigSecretsStore) (Settings, error) {
	if secrets == nil {
		return Settings{}, fmt.Errorf("gdrive: no secrets store")
	}
	all, err := secrets.GetAll(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("gdrive: read settings: %w", err)
	}
	return settingsFrom(all), nil
}

func settingsFrom(all map[string]string) Settings {
	return Settings{
		ClientID:     strings.TrimSpace(all[SecretClientID]),
		ClientSecret: strings.TrimSpace(all[SecretClientSecret]),
		RefreshToken: strings.TrimSpace(all[SecretRefreshToken]),
		Account:      strings.TrimSpace(all[SecretAccount]),
		FolderID:     strings.TrimSpace(all[SecretFolderID]),
		DriveID:      strings.TrimSpace(all[SecretDriveID]),
		ServiceAcct:  all[SecretServiceAccount],
		Scopes:       strings.TrimSpace(all[SecretScopes]),
	}
}

// NewFromSettings builds a client from stored settings.
func NewFromSettings(ctx context.Context, s Settings) (*Client, error) {
	return New(ctx, Config{
		ClientID:           s.ClientID,
		ClientSecret:       s.ClientSecret,
		RefreshToken:       s.RefreshToken,
		ServiceAccountJSON: []byte(s.ServiceAcct),
		FolderID:           s.FolderID,
		DriveID:            s.DriveID,
	})
}

// NewFromStore loads the settings and builds a client in one step. It returns
// ErrNotConnected when nothing is configured yet, which callers treat as
// "the feature is off" rather than as a failure.
func NewFromStore(ctx context.Context, secrets store.ConfigSecretsStore) (*Client, error) {
	s, err := LoadSettings(ctx, secrets)
	if err != nil {
		return nil, err
	}
	if !s.Connected() {
		return nil, ErrNotConnected
	}
	return NewFromSettings(ctx, s)
}

// ReadersFromStore loads the settings and returns the clients that may read
// Drive links (see Readers).
func ReadersFromStore(ctx context.Context, secrets store.ConfigSecretsStore) ([]*Client, error) {
	s, err := LoadSettings(ctx, secrets)
	if err != nil {
		return nil, err
	}
	return Readers(ctx, s)
}

// ErrNotConnected means no Google Drive account has been connected.
var ErrNotConnected = fmt.Errorf("gdrive: no Google account connected")

// ErrAuthExpired means a Google account was connected but its authorisation
// has lapsed, so it must be connected again.
var ErrAuthExpired = fmt.Errorf("gdrive: the Google authorisation has expired or been revoked — connect the account again")
