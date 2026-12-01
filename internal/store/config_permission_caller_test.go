package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// fakePermStore records which IDs a check was made for.
type fakePermStore struct {
	ConfigPermissionStore
	single []string
	multi  [][]string
}

func (f *fakePermStore) CheckPermission(_ context.Context, _ uuid.UUID, _, _, userID string) (bool, error) {
	f.single = append(f.single, userID)
	return false, nil
}

func (f *fakePermStore) CheckPermissionAny(_ context.Context, _ uuid.UUID, _, _ string, userIDs []string) (bool, error) {
	f.multi = append(f.multi, userIDs)
	return true, nil
}

func TestCheckCallerPermission(t *testing.T) {
	agent := uuid.New()

	// Linked sender: both the account and the person code are evaluated together.
	f := &fakePermStore{}
	ctx := WithVerifiedPerson(context.Background(), &VerifiedPerson{UserID: "HS0006"})
	ok, err := CheckCallerPermission(ctx, f, agent, "group:x:1", ConfigTypeFileWriter, "uid-1")
	if err != nil || !ok || len(f.multi) != 1 || len(f.single) != 0 {
		t.Fatalf("linked sender: ok=%v err=%v multi=%v single=%v", ok, err, f.multi, f.single)
	}
	if got := f.multi[0]; len(got) != 2 || got[0] != "uid-1" || got[1] != "HS0006" {
		t.Fatalf("expected [uid-1 HS0006], got %v", got)
	}

	// Unlinked sender: only the account is evaluated.
	f = &fakePermStore{}
	if _, err := CheckCallerPermission(context.Background(), f, agent, "group:x:1", ConfigTypeFileWriter, "uid-2"); err != nil {
		t.Fatal(err)
	}
	if len(f.single) != 1 || f.single[0] != "uid-2" || len(f.multi) != 0 {
		t.Fatalf("unlinked sender: single=%v multi=%v", f.single, f.multi)
	}
}
