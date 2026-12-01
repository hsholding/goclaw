//go:build sqlite || sqliteonly

package sqlitestore

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// Same precedence as the PG store; the verdict also reports "no rule".
func TestEvalPermVerdict(t *testing.T) {
	const scope, ct = "agent", "cron"
	ids := []string{"uid-1", "HS0006"}
	cases := []struct {
		name string
		rows []permRow
		want store.PermissionVerdict
	}{
		{"no rules", nil, store.PermissionNoRule},
		{"other type only", []permRow{{Scope: "*", ConfigType: "file_writer", Permission: "allow", UserID: "HS0006"}}, store.PermissionNoRule},
		{"wildcard deny", []permRow{{Scope: "*", ConfigType: ct, Permission: "deny", UserID: "*"}}, store.PermissionDeny},
		{"owner allow beats wildcard deny", []permRow{
			{Scope: "*", ConfigType: ct, Permission: "deny", UserID: "*"},
			{Scope: "*", ConfigType: ct, Permission: "allow", UserID: "HS0006"},
		}, store.PermissionAllow},
		{"group-only rule does not cover a direct chat", []permRow{{Scope: "group:*", ConfigType: ct, Permission: "deny", UserID: "*"}}, store.PermissionNoRule},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalPermVerdict(tc.rows, scope, ct, ids); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
