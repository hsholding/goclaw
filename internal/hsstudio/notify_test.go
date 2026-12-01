package hsstudio

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type sent struct{ to, text string }

type fakeZalo struct {
	out         []sent
	unreachable map[string]string // code → reason
	down        bool              // every send fails in a way worth retrying
	claimed     map[string]bool
	released    []string
}

func (f *fakeZalo) notifier() *Notifier {
	if f.claimed == nil {
		f.claimed = map[string]bool{}
	}
	return &Notifier{
		Send: func(_ context.Context, code, text string) error {
			if f.down {
				return errors.New("hàng đợi gửi đang đầy")
			}
			if r, ok := f.unreachable[code]; ok {
				return &Unreachable{Reason: r}
			}
			f.out = append(f.out, sent{code, text})
			return nil
		},
		Staff: func(context.Context) ([]Staff, error) {
			return []Staff{
				{Code: "HS0001", Name: "Thành Phạm"},
				{Code: "HS0006", Name: "Trịnh Minh Pháp"},
				{Code: "HS0007", Name: "Vi Văn Vỹ"},
				{Code: "HS0008", Name: "Mai Điệp"},
				{Code: "HS0017", Name: "Đặng Văn Vỹ"},
			}, nil
		},
		Admin: "HS0001",
		Claim: func(_ context.Context, key string) (bool, error) {
			if f.claimed[key] {
				return false, nil
			}
			f.claimed[key] = true
			return true, nil
		},
		Release: func(_ context.Context, key string) {
			delete(f.claimed, key)
			f.released = append(f.released, key)
		},
	}
}

func (f *fakeZalo) to(code string) []string {
	var out []string
	for _, s := range f.out {
		if s.to == code {
			out = append(out, s.text)
		}
	}
	return out
}

func example(t *testing.T) *Event {
	t.Helper()
	ev, err := Parse([]byte(docExample))
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

const folder = "https://drive.google.com/drive/folders/1jb_6R-7rxTj9M4Lcdq6QLZ13X2AbH_hG"

func TestAPublishedVideoGoesToThePersonByCodeWithThePostKit(t *testing.T) {
	f := &fakeZalo{}
	if err := f.notifier().Handle(context.Background(), example(t)); err != nil {
		t.Fatal(err)
	}
	got := f.to("HS0008")
	if len(got) != 2 {
		t.Fatalf("Mai should get the video and the post kit, got %d messages: %q", len(got), got)
	}
	want := "🎬 Video «Lãi vay hạ nhiệt: Cách khóa rủi ro 36 tháng ở A&K Tower» đã xuất bản cuối (bản 2).\n" +
		"📁 Thư mục hôm nay (video + kịch bản): " + folder
	if got[0] != want {
		t.Fatalf("video message:\n%s\nwant:\n%s", got[0], want)
	}
	for _, part := range []string{
		"📝 Gợi ý đăng bài «Lãi vay hạ nhiệt",
		"🖼 Tiêu đề bìa: KHÓA RỦI RO VAY 36 THÁNG Ở A&K",
		"🎵 TikTok\nLãi vay hạ nhiệt nhưng vẫn sợ thả nổi?\n#AKTower #VayMuaNha",
		"📘 Facebook\nBáo đăng lãi vay hạ nhiệt…\nNhắn Mai nhé!\n#AKTower",
		"📌 Bình luận ghim\nAnh chị đang có sẵn",
	} {
		if !strings.Contains(got[1], part) {
			t.Errorf("post kit lacks %q:\n%s", part, got[1])
		}
	}
	if len(f.to("HS0001")) != 0 {
		t.Fatalf("nothing went wrong, so the admin should hear nothing: %q", f.to("HS0001"))
	}
}

func TestTheSecondVideoOfTheDaySaysItWentIntoTheSameFolder(t *testing.T) {
	f := &fakeZalo{}
	n := f.notifier()
	ev := example(t)
	if err := n.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	ev.ID, ev.Video.Title, ev.Video.Version = "khac", "Video thứ hai", 1
	if err := n.Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	got := f.to("HS0008")
	if len(got) != 4 {
		t.Fatalf("want 2 messages per video, got %d", len(got))
	}
	want := "🎬 Thêm video mới vào thư mục hôm nay: «Video thứ hai».\n📁 " + folder
	if got[2] != want {
		t.Fatalf("second video:\n%s\nwant:\n%s", got[2], want)
	}
}

func TestWithoutACodeAUniqueNameIsUsedAndTheAdminIsToldToFillTheCode(t *testing.T) {
	f := &fakeZalo{}
	ev := example(t)
	ev.Person.Code = ""
	if err := f.notifier().Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(f.to("HS0008")) != 2 {
		t.Fatalf("Mai Điệp is the only Mai and should get the video: %+v", f.out)
	}
	admin := f.to("HS0001")
	if len(admin) != 1 || !strings.Contains(admin[0], "chưa nhập mã nhân sự cho «Mai»") || !strings.Contains(admin[0], "cho Mai Điệp theo tên") {
		t.Fatalf("admin note: %q", admin)
	}
}

func TestANameThatFitsTwoPeopleIsNotGuessed(t *testing.T) {
	f := &fakeZalo{}
	ev := example(t)
	ev.Person = Person{Name: "Văn Vỹ", Login: "vy"}
	if err := f.notifier().Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(f.to("HS0007"))+len(f.to("HS0017")) != 0 {
		t.Fatalf("neither Vỹ should get it: %+v", f.out)
	}
	admin := f.to("HS0001")
	if len(admin) != 1 || !strings.Contains(admin[0], "khớp 2 người (Vi Văn Vỹ, Đặng Văn Vỹ)") || !strings.Contains(admin[0], folder) {
		t.Fatalf("admin should get the folder and the reason: %q", admin)
	}
}

func TestACodeThatIsNotStaffIsReportedNotReplacedByTheName(t *testing.T) {
	f := &fakeZalo{}
	ev := example(t)
	ev.Person.Code = "HS0099" // name is still "Mai", which would match
	if err := f.notifier().Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(f.to("HS0008")) != 0 {
		t.Fatal("a wrong code must not fall back to the name")
	}
	if admin := f.to("HS0001"); len(admin) != 1 || !strings.Contains(admin[0], "mã nhân sự HS0099") {
		t.Fatalf("admin: %q", admin)
	}
}

func TestSomeoneTheBotCannotReachIsPassedToTheAdminWithTheLink(t *testing.T) {
	f := &fakeZalo{unreachable: map[string]string{"HS0008": "chưa từng nhắn cho nick bot hiện tại"}}
	if err := f.notifier().Handle(context.Background(), example(t)); err != nil {
		t.Fatal(err)
	}
	admin := f.to("HS0001")
	if len(admin) != 1 || !strings.Contains(admin[0], "chưa gửi được video") ||
		!strings.Contains(admin[0], "cho Mai Điệp: chưa từng nhắn cho nick bot hiện tại") || !strings.Contains(admin[0], folder) {
		t.Fatalf("admin: %q", admin)
	}
	if len(f.released) != 1 {
		t.Fatal("the folder was never announced, so its claim must be dropped")
	}
}

func TestWhenZaloIsDownNothingIsSentAndHSStudioIsAskedToRetry(t *testing.T) {
	f := &fakeZalo{down: true}
	err := f.notifier().Handle(context.Background(), example(t))
	if err == nil {
		t.Fatal("a passing failure must come back so HS Studio resends")
	}
	if len(f.claimed) != 0 {
		t.Fatal("the retry must announce the folder as new again")
	}
}

func TestWithoutDriveThePersonGetsTheInternalLinkAndTheAdminHearsWhy(t *testing.T) {
	f := &fakeZalo{}
	ev := example(t)
	ev.Drive.Error = []byte(`"quota exceeded"`)
	ev.Message = "Video «X» của Mai đã xuất bản cuối. Tải: http://192.168.5.26:8800/api/ket-noi/tai/x/cuoi.mp4"
	if err := f.notifier().Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	mai := f.to("HS0008")
	if len(mai) == 0 || !strings.Contains(mai[0], "http://192.168.5.26:8800") || !strings.Contains(mai[0], "chỉ mở được trong mạng công ty") {
		t.Fatalf("Mai: %q", mai)
	}
	admin := f.to("HS0001")
	if len(admin) != 1 || !strings.Contains(admin[0], "Google Drive báo lỗi: quota exceeded") {
		t.Fatalf("admin: %q", admin)
	}
}

func TestAFolderLinkThatIsNotDriveIsNotPassedOn(t *testing.T) {
	f := &fakeZalo{}
	ev := example(t)
	ev.Drive.Folder = "https://example.com/drive/folders/x"
	if err := f.notifier().Handle(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	for _, s := range f.out {
		if strings.Contains(s.text, "example.com") {
			t.Fatalf("a non-Drive link was sent: %q", s.text)
		}
	}
	if admin := f.to("HS0001"); len(admin) != 1 || !strings.Contains(admin[0], "không phải link Google Drive") {
		t.Fatalf("admin: %q", admin)
	}
}

func TestAFailedRenderAndATestGoToTheAdminOnly(t *testing.T) {
	f := &fakeZalo{}
	n := f.notifier()
	failed := &Event{Kind: EventFailed, Person: Person{Name: "Mai", Code: "HS0008"},
		Video: Video{Title: "Video lỗi"}, Failure: []byte(`"ffmpeg exited 1"`)}
	if err := n.Handle(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	if err := n.Handle(context.Background(), &Event{Kind: EventTest}); err != nil {
		t.Fatal(err)
	}
	if len(f.to("HS0008")) != 0 {
		t.Fatal("a render failure is for the admin")
	}
	admin := f.to("HS0001")
	if len(admin) != 2 || admin[0] != "⚠️ HS Studio dựng video lỗi: «Video lỗi» của Mai.\nffmpeg exited 1" ||
		!strings.Contains(admin[1], "webhook đã nối xong") {
		t.Fatalf("admin: %q", admin)
	}
}

func TestADraftIsLeftAlone(t *testing.T) {
	f := &fakeZalo{}
	if err := f.notifier().Handle(context.Background(), &Event{Kind: EventDraft, Person: Person{Code: "HS0008"}}); err != nil {
		t.Fatal(err)
	}
	if len(f.out) != 0 {
		t.Fatalf("drafts are not passed on: %+v", f.out)
	}
}

func TestPostKitSkipsWhatIsMissingAndTidiesHashtags(t *testing.T) {
	got := postKitText("T", &PostKit{TikTok: &Caption{Hashtags: []string{"AKTower", "#Vay Mua", "", "#ok"}}})
	want := "📝 Gợi ý đăng bài «T»\n\n🎵 TikTok\n#AKTower #ok"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if postKitText("T", &PostKit{}) != "" || postKitText("T", nil) != "" {
		t.Fatal("an empty kit sends nothing")
	}
}
