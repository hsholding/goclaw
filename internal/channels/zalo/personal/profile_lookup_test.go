package personal

import (
	"testing"
	"time"
)

func TestAFoundProfileIsRead(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	p := parseFoundProfile([]byte(`{"uid":"123","display_name":"Hoang Vung","avatar":"https://s240-ava-talk.zadn.vn/a.jpg","gender":1,"sdob":"02/07/1990","globalId":"ignored-here"}`), now)
	if p == nil || p.AccountID != "123" || p.Name != "Hoang Vung" || p.Gender != "female" || p.BirthDate != "1990-07-02" || p.BirthYear != 1990 {
		t.Fatalf("got %+v", p)
	}
	if p.GlobalID != "" {
		t.Fatal("the globalId must come only from the verified lookup")
	}
	p = parseFoundProfile([]byte(`{"uid":456,"zalo_name":"Minh","gender":"0","sdob":"02/07"}`), now)
	if p.AccountID != "456" || p.Gender != "male" || p.BirthDate != "" {
		t.Fatalf("got %+v", p)
	}
	if parseFoundProfile([]byte(`null`), now) != nil {
		t.Fatal("null is no profile")
	}
}
