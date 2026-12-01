package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/channels"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

type staffFixture struct {
	sa       *StaffAccess
	contacts *fakeDirContacts
	tenants  *fakeDirTenants
	phones   map[string]string // phone digits → uid
	members  map[string][]channels.GroupMember
	friends  []string
	sent     map[string]string // uid → message
	recorded map[string]string // uid → message written into their session
	thao     store.TenantUserData
}

func newStaffFixture() *staffFixture {
	f := &staffFixture{phones: map[string]string{}, members: map[string][]channels.GroupMember{}, sent: map[string]string{}, recorded: map[string]string{}}
	person := func(code, name string, meta map[string]string) store.TenantUserData {
		raw, _ := json.Marshal(meta)
		return store.TenantUserData{ID: uuid.New(), UserID: code, DisplayName: new(name), Metadata: raw}
	}
	owner := person("HS0001", "Thành Phạm", map[string]string{"level": "chu"})
	mai := person("HS0008", "Mai Điệp", map[string]string{"level": "quan-ly"})
	f.thao = person("HS0009", "Tạ Văn Thảo", map[string]string{"level": "nhan-vien"})
	nhung := person("HS0012", "Nhung Nguyen", map[string]string{"external": "ban-be"})
	f.tenants = &fakeDirTenants{people: []store.TenantUserData{owner, mai, f.thao, nhung}}

	contact := func(uid, name string, merged *uuid.UUID) store.ChannelContact {
		return store.ChannelContact{ID: uuid.New(), ChannelType: "zalo_personal", ChannelInstance: new("zl"),
			SenderID: uid, DisplayName: new(name), ContactType: "user", MergedID: merged}
	}
	f.contacts = &fakeDirContacts{contacts: []store.ChannelContact{
		contact("u-owner", "Thành Phạm", &owner.ID),
		contact("u-mai", "Mai Điệp", &mai.ID),
		contact("u-nhung", "Nhung", &nhung.ID),
	}}
	f.members["g-hs"] = []channels.GroupMember{
		{MemberID: "u-owner", Name: "Thành Phạm"}, {MemberID: "u-bot", Name: "Khởi Tâm"},
		{MemberID: "u-thao-grp", Name: "Tạ Thảo"}, {MemberID: "u-phu", Name: "Hoàng Phú"},
	}
	f.members["g-other"] = []channels.GroupMember{{MemberID: "u-stranger", Name: "Hoàng Phú"}}

	staff := []DirectoryCRMStaff{
		{Name: "Phạm Chí Thành", Phone: "0901000001", PersonCode: "HS0001"},
		{Name: "Điệp Thị Mai", Phone: "0901000008"},
		{Name: "Tạ Văn Thảo", Phone: "0901000009"},
		{Name: "Hoàng Văn Phú", Phone: "0901000015"},
		{Name: "Vi Văn Vỹ", Phone: "0901000007"},
		{Name: "Đặng Văn Vỹ", Phone: "0901000016"},
	}
	deps := DirectoryAccessDeps{
		Contacts:   f.contacts,
		Tenants:    f.tenants,
		ListPeople: func(context.Context, uuid.UUID) ([]store.TenantUserData, error) { return f.tenants.people, nil },
		ListGroupMembers: func(_ context.Context, _, chatID string) ([]channels.GroupMember, error) {
			return f.members[chatID], nil
		},
		CRMStaff: func(context.Context, string) ([]DirectoryCRMStaff, error) { return staff, nil },
		FindAccountByPhone: func(_ context.Context, _, phone string) (string, string, error) {
			if uid := f.phones[phone]; uid != "" {
				return uid, "Zalo " + uid, nil
			}
			return "", "", nil
		},
	}
	f.sa = NewStaffAccess(deps, StaffAccessDeps{
		ListGroups: func(context.Context, string) ([]channels.GroupInfo, error) {
			return []channels.GroupInfo{{GroupID: "g-hs", Name: "Nhóm HS"}, {GroupID: "g-other", Name: "Nhóm ngoài"}}, nil
		},
		SendFriendRequest: func(_ context.Context, _, uid, _ string) (channels.FriendRequestResult, error) {
			f.friends = append(f.friends, uid)
			return channels.FriendRequestSent, nil
		},
		SendDirect: func(_ context.Context, _, uid, text string) error {
			f.sent[uid] = text
			return nil
		},
		RecordSent: func(_ context.Context, _, uid, text string) { f.recorded[uid] = text },
	})
	f.sa.pause = 0
	phoneLookups.Lock()
	phoneLookups.m = map[string]phoneLookup{} // the cache is process-wide
	phoneLookups.Unlock()
	return f
}

func (f *staffFixture) req() StaffRequest {
	return StaffRequest{ChannelType: "zalo_personal", Channel: "zl", Locale: "vi",
		Caller: &store.VerifiedPerson{UserID: "HS0001", Level: "chu"}}
}

func (f *staffFixture) linkedTo(uid string) *uuid.UUID {
	for _, c := range f.contacts.contacts {
		if c.SenderID == uid {
			return c.MergedID
		}
	}
	return nil
}

func TestStaffTargetsParse(t *testing.T) {
	got := parseStaffTargets("anh Tạ Văn Thảo, chị Nguyễn Quỳnh Trâm; Hoàng Phú = Phú HS\ntạ văn thảo")
	if len(got) != 3 {
		t.Fatalf("want 3 targets (the repeat dropped), got %+v", got)
	}
	if got[0].honorific != "anh" || got[0].query != "Tạ Văn Thảo" {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].honorific != "chị" || got[1].query != "Nguyễn Quỳnh Trâm" {
		t.Errorf("second: %+v", got[1])
	}
	if got[2].query != "Hoàng Phú" || got[2].nick != "Phú HS" {
		t.Errorf("third: %+v", got[2])
	}
	if !IsStaffAll("tất cả") || !IsStaffAll("tatca") || IsStaffAll("Tạ Văn Thảo") {
		t.Error("IsStaffAll")
	}
	if StaffAnswer("OK") != "ok" || StaffAnswer("huỷ") != "cancel" || StaffAnswer("Tạ Văn Thảo") != "" {
		t.Error("StaffAnswer")
	}
}

// A nickname is weak evidence: it must carry two words of the full name,
// the given name among them.
func TestNickFitsPerson(t *testing.T) {
	cases := []struct {
		nick, name string
		want       bool
	}{
		{"Tạ Thảo", "Tạ Văn Thảo", true},
		{"Nguyễn Ngoán Hs Holding", "Nguyễn Trọng Ngoán", true},
		{"Nguyễn Trọng Ngoán Property", "Nguyễn Trọng Ngoán", true},
		{"Thảo", "Tạ Văn Thảo", false},            // one word says too little
		{"Thanh Vỹ", "Vi Văn Vỹ", false},          // "Thanh" is not in the name
		{"Tạ Văn", "Tạ Văn Thảo", false},          // the given name is missing
		{"Tạ Thảo Insight", "Tạ Văn Thảo", false}, // an extra word that is not noise
	}
	for _, c := range cases {
		if got := nickFitsPerson(c.nick, []string{c.name}); got != c.want {
			t.Errorf("nickFitsPerson(%q, %q) = %v, want %v", c.nick, c.name, got, c.want)
		}
	}
}

func TestStaffCheckSortsEveryoneIntoTheirSection(t *testing.T) {
	f := newStaffFixture()
	out := f.sa.Check(context.Background(), f.req())
	for _, want := range []string{"Đang nhắn được: 2", "Mai Điệp", "Chưa kích hoạt: 1", "Tạ Văn Thảo · có SĐT trên CRM",
		"Có trên Ant CRM, chưa có trong danh bạ bot: 3", "Hoàng Văn Phú", "Người ngoài công ty đã liên kết: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %q:\n%s", want, out)
		}
	}
	// "Điệp Thị Mai" in the CRM is "Mai Điệp" in the directory, not a stranger.
	if strings.Contains(out, "Điệp Thị Mai") {
		t.Errorf("CRM name of a directory person listed as CRM-only:\n%s", out)
	}
}

func TestActivateByPhoneLinksAndWritesFirst(t *testing.T) {
	f := newStaffFixture()
	f.phones["0901000009"] = "u-thao"
	ctx := context.Background()
	preview := f.sa.PlanActivate(ctx, f.req(), "anh Tạ Văn Thảo")
	if !strings.Contains(preview, "tìm theo SĐT") || !strings.Contains(preview, "anh Thảo") {
		t.Fatalf("preview:\n%s", preview)
	}
	if f.linkedTo("u-thao") != nil || len(f.sent) > 0 {
		t.Fatal("the preview changed something")
	}
	out := f.sa.ConfirmActivate(ctx, f.req())
	if !strings.Contains(out, "✅") {
		t.Fatalf("result:\n%s", out)
	}
	if id := f.linkedTo("u-thao"); id == nil || *id != f.thao.ID {
		t.Fatal("the account was not linked to the person")
	}
	if len(f.friends) != 1 || f.friends[0] != "u-thao" {
		t.Errorf("friend requests: %v", f.friends)
	}
	if msg := f.sent["u-thao"]; !strings.Contains(msg, "Dạ em chào anh Thảo") {
		t.Errorf("welcome: %q", msg)
	}
	if f.recorded["u-thao"] != f.sent["u-thao"] {
		t.Errorf("the welcome was not written into their conversation: %q", f.recorded["u-thao"])
	}
	// The plan is used up.
	if out := f.sa.ConfirmActivate(ctx, f.req()); !strings.Contains(out, "Không có gì đang chờ") {
		t.Errorf("second ok: %s", out)
	}
}

// No account for the phone number: a group with the owner in it is the
// fallback, and a group without the owner is not.
func TestActivateFallsBackToAGroupWithTheOwner(t *testing.T) {
	f := newStaffFixture()
	ctx := context.Background()
	preview := f.sa.PlanActivate(ctx, f.req(), "Tạ Văn Thảo, Hoàng Văn Phú")
	if !strings.Contains(preview, "\"Tạ Thảo\" (trong nhóm Nhóm HS") || !strings.Contains(preview, "\"Hoàng Phú\" (trong nhóm Nhóm HS") {
		t.Fatalf("preview:\n%s", preview)
	}
	if !strings.Contains(preview, "thêm vào danh bạ bot với mã HS0013") {
		t.Errorf("a CRM-only person should be added with the next code:\n%s", preview)
	}
	f.sa.ConfirmActivate(ctx, f.req())
	if f.linkedTo("u-thao-grp") == nil || f.linkedTo("u-phu") == nil {
		t.Fatal("accounts not linked")
	}
	if f.linkedTo("u-stranger") != nil {
		t.Fatal("linked a namesake from a group the owner is not in")
	}
	found := false
	for _, p := range f.tenants.people {
		if p.UserID == "HS0013" && personName(p) == "Hoàng Văn Phú" && strings.Contains(string(p.Metadata), "nhan-vien") {
			found = true
		}
	}
	if !found {
		t.Error("Hoàng Văn Phú was not added to the directory as nhan-vien")
	}
}

func TestActivateRefusesWhatItCannotTell(t *testing.T) {
	f := newStaffFixture()
	ctx := context.Background()
	// Two accounts fit the name in a shared group: ask, do not guess.
	f.members["g-hs"] = append(f.members["g-hs"], channels.GroupMember{MemberID: "u-thao-2", Name: "Tạ Văn Thảo"})
	preview := f.sa.PlanActivate(ctx, f.req(), "Tạ Văn Thảo")
	if !strings.Contains(preview, "nhiều nick") || f.sa.PendingCount(f.req(), StaffKindActivate) != 0 {
		t.Fatalf("ambiguous nicks should not make a plan:\n%s", preview)
	}
	// The pin picks one.
	preview = f.sa.PlanActivate(ctx, f.req(), "Tạ Văn Thảo = Tạ Văn Thảo")
	if f.sa.PendingCount(f.req(), StaffKindActivate) != 1 || !strings.Contains(preview, "\"Tạ Văn Thảo\" (trong nhóm") {
		t.Fatalf("pinned nick:\n%s", preview)
	}

	// Owner, outsiders and people already active are left alone.
	preview = f.sa.PlanActivate(ctx, f.req(), "Thành Phạm, Nhung Nguyen, Mai Điệp, Ai Đó Lạ")
	for _, want := range []string{"là chủ", "người ngoài công ty", "đã nhắn được với bot rồi", "không có trong danh bạ bot lẫn Ant CRM"} {
		if !strings.Contains(preview, want) {
			t.Errorf("missing %q:\n%s", want, preview)
		}
	}

	// A nickname registered to a namesake's phone is refused.
	f2 := newStaffFixture()
	f2.members["g-hs"] = append(f2.members["g-hs"], channels.GroupMember{MemberID: "u-vy", Name: "Văn Vỹ"})
	f2.phones["0901000016"] = "u-vy" // Đặng Văn Vỹ's phone
	preview = f2.sa.PlanActivate(ctx, f2.req(), "Vi Văn Vỹ")
	if !strings.Contains(preview, "là của SĐT Đặng Văn Vỹ") {
		t.Errorf("namesake not caught:\n%s", preview)
	}
}

func TestActivateAllTakesEveryoneNotActive(t *testing.T) {
	f := newStaffFixture()
	f.phones["0901000009"] = "u-thao"
	preview := f.sa.PlanActivate(context.Background(), f.req(), "tatca")
	if !strings.Contains(preview, "Tạ Văn Thảo") || !strings.Contains(preview, "Hoàng Văn Phú") {
		t.Fatalf("preview:\n%s", preview)
	}
	if strings.Contains(preview, "1. Mai Điệp") || strings.Contains(preview, "Nhung") {
		t.Errorf("active or external people taken:\n%s", preview)
	}
}

func TestRevokeUnlinksAfterOK(t *testing.T) {
	f := newStaffFixture()
	ctx := context.Background()
	preview := f.sa.PlanRevoke(ctx, f.req(), "Mai Điệp, Thành Phạm, Tạ Văn Thảo")
	for _, want := range []string{"Thu hồi 1 người", "\"Mai Điệp\"", "là chủ", "Tạ Văn Thảo — chưa kích hoạt", "Không thu hồi:"} {
		if !strings.Contains(preview, want) {
			t.Errorf("missing %q:\n%s", want, preview)
		}
	}
	if f.linkedTo("u-mai") == nil {
		t.Fatal("the preview unlinked")
	}
	if out := f.sa.Cancel(ctx, f.req(), StaffKindRevoke); !strings.Contains(out, "Đã huỷ") {
		t.Errorf("cancel: %s", out)
	}
	f.sa.PlanRevoke(ctx, f.req(), "Mai Điệp")
	f.sa.ConfirmRevoke(ctx, f.req())
	if f.linkedTo("u-mai") != nil {
		t.Fatal("not unlinked")
	}
	if len(f.sent) > 0 {
		t.Error("a revoked person was written to")
	}
}

func TestStaffTemplatesOverrideTheDefault(t *testing.T) {
	f := newStaffFixture()
	f.sa.extra.Templates = func() (string, string) {
		return "Chào {ten}, em là Khởi Tâm của HS Holding. {xung_ho} cần gì cứ nhắn.", ""
	}
	welcome, note := f.sa.messagesFor("vi", "chị", "Nguyễn Quỳnh Trâm")
	if welcome != "Chào chị Trâm, em là Khởi Tâm của HS Holding. chị cần gì cứ nhắn." {
		t.Errorf("welcome: %q", welcome)
	}
	if !strings.Contains(note, "chị") {
		t.Errorf("note falls back to the built-in text: %q", note)
	}
	if w, _ := f.sa.messagesFor("vi", "", "Mai Điệp"); !strings.Contains(w, "anh/chị Mai Điệp") {
		t.Errorf("two-word names are kept whole: %q", w)
	}
}

// A search that failed is not the same as an account that does not exist:
// the owner is told to try again, not that the person has no Zalo.
func TestActivateSaysSoWhenTheLookupFailed(t *testing.T) {
	f := newStaffFixture()
	f.sa.dir.deps.FindAccountByPhone = func(context.Context, string, string) (string, string, error) {
		return "", "", fmt.Errorf("rate limited")
	}
	f.sa.extra.ListGroups = func(context.Context, string) ([]channels.GroupInfo, error) {
		return nil, fmt.Errorf("not connected")
	}
	preview := f.sa.PlanActivate(context.Background(), f.req(), "Tạ Văn Thảo")
	if !strings.Contains(preview, "chưa tra được nick Zalo lúc này") || strings.Contains(preview, "không tìm được nick Zalo") {
		t.Errorf("preview:\n%s", preview)
	}
}
