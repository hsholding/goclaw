package pg

import (
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// A caller known by a platform sender ID and a person code: rules keyed by
// either ID are individual rules; a deny on either still beats any allow.
func TestEvalPermRowsAny(t *testing.T) {
	const scope, ct = "group:zl:123", "file_writer"
	ids := []string{"uid-1", "HS0006"}
	row := func(user, perm string) permRow {
		return permRow{Scope: scope, ConfigType: ct, Permission: perm, UserID: user}
	}
	cases := []struct {
		name string
		rows []permRow
		want bool
	}{
		{"no rules", nil, false},
		{"grant to the person covers this account", []permRow{row("HS0006", "allow")}, true},
		{"grant to the account still works", []permRow{row("uid-1", "allow")}, true},
		{"wildcard allow", []permRow{row("*", "allow")}, true},
		{"deny on the account beats allow on the person", []permRow{row("HS0006", "allow"), row("uid-1", "deny")}, false},
		{"deny on the person beats wildcard allow", []permRow{row("*", "allow"), row("HS0006", "deny")}, false},
		{"grant to someone else does not apply", []permRow{row("HS0007", "allow")}, false},
		{"other scope ignored", []permRow{{Scope: "group:zl:999", ConfigType: ct, Permission: "allow", UserID: "HS0006"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evalPermRowsAny(tc.rows, scope, ct, ids); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	// The verdict tells an explicit deny apart from no matching rule.
	verdicts := []struct {
		name string
		rows []permRow
		want store.PermissionVerdict
	}{
		{"no rules", nil, store.PermissionNoRule},
		{"rule for another type only", []permRow{{Scope: scope, ConfigType: "cron", Permission: "deny", UserID: "*"}}, store.PermissionNoRule},
		{"wildcard deny", []permRow{row("*", "deny")}, store.PermissionDeny},
		{"person allow beats wildcard deny", []permRow{row("*", "deny"), row("HS0006", "allow")}, store.PermissionAllow},
		{"any-scope rule applies", []permRow{{Scope: "*", ConfigType: ct, Permission: "deny", UserID: "*"}}, store.PermissionDeny},
	}
	for _, tc := range verdicts {
		t.Run("verdict/"+tc.name, func(t *testing.T) {
			if got := evalPermVerdict(tc.rows, scope, ct, ids); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}

	// Single-ID wrapper keeps its old behaviour.
	if !evalPermRows([]permRow{row("uid-1", "allow")}, scope, ct, "uid-1") || evalPermRows([]permRow{row("HS0006", "allow")}, scope, ct, "uid-1") {
		t.Fatal("evalPermRows single-ID behaviour changed")
	}
}
