package gdrive

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Connecting a personal Google account is a one-time browser consent:
//
//	1. AuthURL() builds the Google consent page link.
//	2. The person opens it, picks their account and approves.
//	3. Google redirects back to redirectURI with a one-time code.
//	4. ExchangeCode() turns that code into a refresh token, which is stored
//	   and used from then on without any further interaction.
//
// access_type=offline plus prompt=consent is what makes Google return a
// refresh token: without the prompt it is only issued the very first time an
// account approves the app, so a re-connect would silently yield none.

func oauthConfig(clientID, clientSecret, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     google.Endpoint,
		RedirectURL:  redirectURI,
		// Upload into the bot's own files, and read the folders people hand
		// it. Read access is what lets a Drive link be fetched without the
		// owner downloading and re-sending every file.
		Scopes: []string{Scope, ScopeReadOnly},
	}
}

// AuthURL returns the Google consent URL to open in a browser.
func AuthURL(clientID, clientSecret, redirectURI, state string) (string, error) {
	if clientID == "" || clientSecret == "" {
		return "", fmt.Errorf("gdrive: client_id and client_secret are required")
	}
	if !strings.HasPrefix(redirectURI, "http://") && !strings.HasPrefix(redirectURI, "https://") {
		return "", fmt.Errorf("gdrive: redirect_uri must be an http(s) URL")
	}
	return oauthConfig(clientID, clientSecret, redirectURI).AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
		// Keeping the account picker visible avoids silently connecting
		// whichever account the browser happens to be signed into.
		oauth2.SetAuthURLParam("include_granted_scopes", "true"),
	), nil
}

// ExchangeCode turns the one-time code from the redirect into a refresh
// token, and returns the scopes the person actually granted: Google lets them
// untick read access on the consent screen.
func ExchangeCode(ctx context.Context, clientID, clientSecret, redirectURI, code string) (refreshToken, scopes string, err error) {
	if code == "" {
		return "", "", fmt.Errorf("gdrive: authorization code is empty")
	}
	token, err := oauthConfig(clientID, clientSecret, redirectURI).Exchange(ctx, code)
	if err != nil {
		return "", "", fmt.Errorf("gdrive: exchange authorization code: %w", err)
	}
	if token.RefreshToken == "" {
		return "", "", fmt.Errorf("gdrive: Google returned no refresh token — reconnect and make sure the consent screen appears")
	}
	scopes, _ = token.Extra("scope").(string)
	return token.RefreshToken, scopes, nil
}

// NewState returns an unguessable value tying a consent redirect back to the
// request that started it (CSRF protection).
func NewState() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failing is fatal for a security token; surface it as an
		// obviously invalid state rather than a predictable one.
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
