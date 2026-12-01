package gdrive

import (
	"context"
	"errors"
	"testing"
)

func TestParseLink(t *testing.T) {
	for _, c := range []struct{ in, id, key string }{
		{"https://drive.google.com/drive/folders/1AbCdEfGhIjKlMnOp?usp=sharing", "1AbCdEfGhIjKlMnOp", ""},
		{"https://drive.google.com/drive/u/0/folders/1AbCdEfGhIjKlMnOp", "1AbCdEfGhIjKlMnOp", ""},
		{"https://drive.google.com/file/d/1knM1ln5n93mrLiEhH/view?usp=share_link", "1knM1ln5n93mrLiEhH", ""},
		{"https://docs.google.com/document/d/1DocIdDocIdDoc/edit", "1DocIdDocIdDoc", ""},
		{"https://docs.google.com/spreadsheets/d/1SheetSheetSheet/edit#gid=0", "1SheetSheetSheet", ""},
		{"https://drive.google.com/open?id=1OpenOpenOpen&resourcekey=0-abc", "1OpenOpenOpen", "0-abc"},
		{"1BareIdBareId", "1BareIdBareId", ""},
	} {
		id, key, ok := ParseLink(c.in)
		if !ok || id != c.id || key != c.key {
			t.Errorf("ParseLink(%q) = %q %q %v", c.in, id, key, ok)
		}
	}
	for _, bad := range []string{"", "https://example.com/file/d/1AbCdEfGhIjKlMnOp", "https://drive.google.com/", "not a link"} {
		if _, _, ok := ParseLink(bad); ok {
			t.Errorf("ParseLink(%q) accepted", bad)
		}
	}
}

func TestReadersNeedReadAccess(t *testing.T) {
	ctx := context.Background()
	if _, err := Readers(ctx, Settings{}); !errors.Is(err, ErrNotConnected) {
		t.Errorf("nothing connected: %v", err)
	}
	uploadOnly := Settings{ClientID: "c", ClientSecret: "s", RefreshToken: "r", Scopes: Scope}
	if _, err := Readers(ctx, uploadOnly); !errors.Is(err, ErrNoReadAccess) {
		t.Errorf("upload-only account: %v", err)
	}
	withRead := uploadOnly
	withRead.Scopes = Scope + " " + ScopeReadOnly
	if r, err := Readers(ctx, withRead); err != nil || len(r) != 1 {
		t.Errorf("account with read access: %d readers, %v", len(r), err)
	}
}
