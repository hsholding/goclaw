// Package antcrm receives and verifies webhooks from the Ant CRM customer
// module, and (later) calls its read API on behalf of a verified person.
//
// Nothing here trusts the network. A delivery is acted on only when it
// carries a signature made with the shared secret, arrived inside the replay
// window, and has not been seen before. Ant CRM retries until it gets a 2xx
// and its admin screen can resend a delivery that already succeeded, so
// "seen before" has to survive a gateway restart — otherwise a redelivery
// messages a real person a second time.
package antcrm

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Headers Ant CRM sends with every delivery.
const (
	HeaderEvent     = "X-Ant-Event"
	HeaderDelivery  = "X-Ant-Delivery"
	HeaderTimestamp = "X-Ant-Timestamp"
	HeaderSignature = "X-Ant-Signature"
)

// EventTest is the delivery the "Gửi thử" button sends. It carries no
// customer, so it is acknowledged and nothing else.
const EventTest = "webhook.test"

// replayWindow bounds how old a signed delivery may be. A signature stays
// valid for ever against the secret, so without this a delivery captured
// today could be replayed next month. Ant CRM's own retries run well inside
// this, and a delivery older than it would be stale news anyway.
const replayWindow = 5 * time.Minute

// Errors a caller turns into a status code. They are deliberately coarse:
// an unauthenticated caller learns only that it was refused, never which
// check it failed.
var (
	ErrNoSecret     = errors.New("antcrm: no webhook secret configured")
	ErrBadSignature = errors.New("antcrm: signature does not match")
	ErrStale        = errors.New("antcrm: delivery is outside the replay window")
	ErrMalformed    = errors.New("antcrm: delivery headers are malformed")
)

// Sign produces the value Ant CRM puts in X-Ant-Signature:
// "sha256=" + hex(HMAC-SHA256(secret, "<timestamp>.<body>")).
func Sign(secret string, timestamp int64, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", timestamp)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks one delivery's signature and freshness.
//
// now is passed in so the replay window is testable without sleeping, and so
// a clock skew policy can be changed in one place.
func Verify(secret, sigHeader, tsHeader string, body []byte, now time.Time) error {
	if secret == "" {
		return ErrNoSecret
	}
	sigHeader = strings.TrimSpace(sigHeader)
	tsHeader = strings.TrimSpace(tsHeader)
	if sigHeader == "" || tsHeader == "" {
		return ErrMalformed
	}

	ts, err := strconv.ParseInt(tsHeader, 10, 64)
	if err != nil {
		return ErrMalformed
	}

	// Freshness is checked in both directions: a delivery from the future is
	// as suspect as one from last month, and usually means a clock is wrong.
	age := now.Sub(time.Unix(ts, 0))
	if age < 0 {
		age = -age
	}
	if age > replayWindow {
		return ErrStale
	}

	want := Sign(secret, ts, body)
	// Constant time: comparing with == leaks where the first byte differs,
	// which is enough to forge a signature given enough attempts.
	if !hmac.Equal([]byte(want), []byte(sigHeader)) {
		return ErrBadSignature
	}
	return nil
}
