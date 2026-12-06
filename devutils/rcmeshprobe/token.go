package main

// token_dump.go — print the active account's OAuth access token, for probing
// the signaling endpoints. It reuses the CLI's own loader, so what it prints is
// exactly the credential `pigasus remote-control serve` would present.

import (
	"context"
	"fmt"

	"github.com/justwasm/pigasus/internal/features/auth"
)

// oauthToken returns a fresh OAuth access token for the active account.
func oauthToken(ctx context.Context) (string, error) {
	tok, err := auth.LoadTokenUnified()
	if err != nil {
		return "", err
	}
	if fresh, _, err := tok.RefreshIfNeeded(ctx); err == nil && fresh != nil && fresh.Token.AccessToken != "" {
		return fresh.Token.AccessToken, nil
	}
	if tok.Token.AccessToken != "" {
		return tok.Token.AccessToken, nil
	}
	return "", fmt.Errorf("no access token")
}
