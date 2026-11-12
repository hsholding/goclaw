package channels

import (
	"context"
	"errors"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// directoryStore is a ContactStore stub that only answers person lookups.
type directoryStore struct {
	store.ContactStore
	people map[string]*store.VerifiedPerson // key: channelType + ":" + senderID
	err    error
}

func (d *directoryStore) ResolveTenantUserID(context.Context, string, string) (string, error) {
	return "", nil
}

func (d *directoryStore) ResolveTenantPerson(_ context.Context, channelType, senderID string) (*store.VerifiedPerson, error) {
	if d.err != nil {
		return nil, d.err
	}
	return d.people[channelType+":"+senderID], nil
}

func newDirectoryChannel(ds *directoryStore) *BaseChannel {
	c := NewBaseChannel("zl-test", nil, nil)
	c.SetType(TypeZaloPersonal)
	if ds != nil {
		c.SetContactCollector(store.NewContactCollector(ds, nil))
	}
	return c
}

func TestDirectoryPolicy(t *testing.T) {
	ctx := context.Background()
	ds := &directoryStore{people: map[string]*store.VerifiedPerson{
		TypeZaloPersonal + ":111": {UserID: "HS0001"},
		"telegram:222":            {UserID: "HS0002"},
	}}
	c := newDirectoryChannel(ds)

	cases := []struct {
		name   string
		sender string
		want   PolicyResult
	}{
		{"linked sender is admitted", "111", PolicyAllow},
		{"compound sender id is normalised", "111|someone", PolicyAllow},
		{"unlinked sender is denied", "999", PolicyDeny},
		{"person linked on another platform is denied", "222", PolicyDeny},
		{"empty sender is denied", "", PolicyDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := c.CheckDMPolicy(ctx, tc.sender, PolicyDirectory); got != tc.want {
				t.Errorf("CheckDMPolicy = %v, want %v", got, tc.want)
			}
			if got := c.CheckGroupPolicy(ctx, tc.sender, "group-1", PolicyDirectory); got != tc.want {
				t.Errorf("CheckGroupPolicy = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDirectoryPolicyFailsClosed(t *testing.T) {
	ctx := context.Background()

	// No contact collector wired.
	if got := newDirectoryChannel(nil).CheckDMPolicy(ctx, "111", PolicyDirectory); got != PolicyDeny {
		t.Errorf("without a collector: got %v, want PolicyDeny", got)
	}

	// Lookup error.
	failing := newDirectoryChannel(&directoryStore{err: errors.New("db down")})
	if got := failing.CheckDMPolicy(ctx, "111", PolicyDirectory); got != PolicyDeny {
		t.Errorf("on lookup error: got %v, want PolicyDeny", got)
	}

	// The context-free CheckPolicy cannot resolve a person, so it must deny
	// rather than fall through to its "open" default.
	linked := newDirectoryChannel(&directoryStore{people: map[string]*store.VerifiedPerson{TypeZaloPersonal + ":111": {UserID: "HS0001"}}})
	if linked.CheckPolicy("direct", PolicyDirectory, PolicyDirectory, "111") {
		t.Error("CheckPolicy must fail closed for the directory policy")
	}
}
