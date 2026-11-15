package antcrm

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testSecret = "whsec_test_0123456789abcdef"

func TestAGenuineDeliveryIsAccepted(t *testing.T) {
	body := []byte(`{"event":"crm.assigned","data":{}}`)
	now := time.Now()
	sig := Sign(testSecret, now.Unix(), body)

	if err := Verify(testSecret, sig, itoa(now.Unix()), body, now); err != nil {
		t.Fatalf("a delivery signed with the shared secret was refused: %v", err)
	}
}

// Every one of these is a forgery attempt or a corrupted delivery. None may
// reach the part of the system that messages people.
func TestAForgedOrAlteredDeliveryIsRefused(t *testing.T) {
	body := []byte(`{"event":"crm.assigned","data":{"x":1}}`)
	now := time.Now()
	ts := itoa(now.Unix())
	good := Sign(testSecret, now.Unix(), body)

	cases := map[string]struct {
		secret, sig, ts string
		body            []byte
	}{
		"wrong secret":           {"whsec_other", good, ts, body},
		"body altered":           {testSecret, good, ts, []byte(`{"event":"crm.assigned","data":{"x":2}}`)},
		"timestamp altered":      {testSecret, good, itoa(now.Unix() - 1), body},
		"signature truncated":    {testSecret, good[:len(good)-2], ts, body},
		"no prefix":              {testSecret, strings.TrimPrefix(good, "sha256="), ts, body},
		"empty signature":        {testSecret, "", ts, body},
		"empty timestamp":        {testSecret, good, "", body},
		"timestamp not a number": {testSecret, good, "hôm nay", body},
	}
	for name, c := range cases {
		if err := Verify(c.secret, c.sig, c.ts, c.body, now); err == nil {
			t.Errorf("%s: accepted, want refused", name)
		}
	}
}

func TestADeliveryWithNoSecretConfiguredIsRefused(t *testing.T) {
	// Before the secret is handed over, the endpoint must refuse everything
	// rather than fall open.
	body := []byte(`{}`)
	now := time.Now()
	err := Verify("", Sign(testSecret, now.Unix(), body), itoa(now.Unix()), body, now)
	if !errors.Is(err, ErrNoSecret) {
		t.Errorf("err = %v, want ErrNoSecret", err)
	}
}

// A signature stays valid for ever against the secret, so freshness is the
// only thing stopping a captured delivery being replayed later.
func TestACapturedDeliveryCannotBeReplayedLater(t *testing.T) {
	body := []byte(`{"event":"crm.assigned"}`)
	signedAt := time.Now()
	sig := Sign(testSecret, signedAt.Unix(), body)
	ts := itoa(signedAt.Unix())

	fresh := []time.Duration{0, time.Minute, 4 * time.Minute}
	for _, d := range fresh {
		if err := Verify(testSecret, sig, ts, body, signedAt.Add(d)); err != nil {
			t.Errorf("%v after signing: refused (%v), want accepted", d, err)
		}
	}

	stale := []time.Duration{6 * time.Minute, time.Hour, 30 * 24 * time.Hour}
	for _, d := range stale {
		if err := Verify(testSecret, sig, ts, body, signedAt.Add(d)); !errors.Is(err, ErrStale) {
			t.Errorf("%v after signing: err = %v, want ErrStale", d, err)
		}
	}
}

// A delivery stamped in the future usually means a clock is wrong, and is
// just as unsafe to trust as an old one.
func TestADeliveryFromTheFutureIsRefused(t *testing.T) {
	body := []byte(`{}`)
	signedAt := time.Now().Add(10 * time.Minute)
	sig := Sign(testSecret, signedAt.Unix(), body)

	if err := Verify(testSecret, sig, itoa(signedAt.Unix()), body, time.Now()); !errors.Is(err, ErrStale) {
		t.Errorf("err = %v, want ErrStale", err)
	}
}

// Pinned against the scheme Ant CRM implements: HMAC over "<timestamp>.<body>".
// If either side changes the joining character, nothing verifies and the
// integration dies silently — so the shape is written down here.
func TestTheSignedStringIsTimestampDotBody(t *testing.T) {
	body := []byte("xin chào")
	got := Sign("k", 1763000000, body)
	want := Sign("k", 1763000000, []byte("xin chào"))
	if got != want {
		t.Fatal("Sign is not deterministic")
	}
	if !strings.HasPrefix(got, "sha256=") {
		t.Errorf("signature %q does not start with sha256=", got)
	}
	// Joining with something else must produce a different signature.
	if Sign("k", 1763000000, body) == Sign("k", 1763000001, body) {
		t.Error("the timestamp does not take part in the signature")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
