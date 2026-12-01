package kienthuc

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"
)

type memKV struct{ m map[string]string }

func (k *memKV) Get(_ context.Context, key string) (string, error) { return k.m[key], nil }
func (k *memKV) Set(_ context.Context, key, v string) error        { k.m[key] = v; return nil }

var zone = time.FixedZone("ICT", 7*3600)

const seedMD = `# A&K Tower

## Không được nói
- Hoa hồng, thưởng CVTV, chiết khấu riêng của HS.

## Số liệu chuẩn
- Nhận nhà: Quý I/2028 (dự kiến).
- Diện tích đất dự án: 10.141 m².

## Thẻ dự án
- Chủ đầu tư: Công ty A&K.

## Pháp lý
- Giấy phép xây dựng số 2294.

## Một mục lạ
- bị bỏ qua
`

type fixture struct {
	doc   *Doc
	kv    *memKV
	now   time.Time
	units []Unit
	sent  []string
	fail  error
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{kv: &memKV{m: map[string]string{}}, now: time.Date(2026, 11, 28, 5, 30, 0, 0, zone)}
	d := New(f.kv, "HS0001", zone)
	d.now = func() time.Time { return f.now }
	d.Units = func(context.Context) ([]Unit, time.Time, error) {
		return f.units, f.now.Add(-time.Hour), nil
	}
	d.Send = func(_ context.Context, code, text string) error {
		if f.fail != nil {
			return f.fail
		}
		f.sent = append(f.sent, code+": "+text)
		return nil
	}
	if ok, err := d.Seed(context.Background(), ParseSections(seedMD)); err != nil || !ok {
		t.Fatalf("seed: %v %v", ok, err)
	}
	f.doc = d
	f.units = units(10, 4)
	return f
}

// units makes n2 two-bedroom and n3 three-bedroom open apartments in tower A.
func units(n2, n3 int) []Unit {
	var out []Unit
	for i := range n2 {
		out = append(out, Unit{Tower: "Akira", Bed: "2PN", Price: 2.8e9 + float64(i)*1e8})
	}
	for range n3 {
		out = append(out, Unit{Tower: "Akira", Bed: "3PN", Price: 4.1e9})
	}
	return out
}

func approve(t *testing.T, f *fixture) *Version {
	t.Helper()
	if _, err := f.doc.Build(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	v, err := f.doc.Approve(context.Background(), "HS0001", "Phạm Thành")
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSeedReadsOnlyKnownSectionsAndNeverOverwrites(t *testing.T) {
	f := newFixture(t)
	_, text, _ := f.doc.Section(context.Background(), "so lieu chuan")
	if !strings.Contains(text, "10.141") {
		t.Fatalf("figures section: %q", text)
	}
	if ok, _ := f.doc.Seed(context.Background(), []Section{{Name: SectionFigures, Text: "other"}}); ok {
		t.Fatal("a second seed overwrote the sections")
	}
}

func TestFirstVersionIsServedOnlyAfterApproval(t *testing.T) {
	f := newFixture(t)
	if f.doc.Served() != nil {
		t.Fatal("served before any approval")
	}
	dr, err := f.doc.Build(context.Background(), true)
	if err != nil || dr.Empty || !strings.Contains(strings.Join(dr.Lines, " "), "Bản đầu tiên") {
		t.Fatalf("first draft: %+v %v", dr, err)
	}
	if f.doc.Served() != nil {
		t.Fatal("a draft was served")
	}
	v, err := f.doc.Approve(context.Background(), "HS0001", "Phạm Thành")
	if err != nil {
		t.Fatal(err)
	}
	if v.No != 1 || f.doc.Served() == nil || f.doc.Served().ETag != v.ETag || !strings.HasPrefix(v.ETag, `"`) {
		t.Fatalf("version: %+v", v)
	}
	for _, want := range []string{Title, "## Số liệu chuẩn", "10.141", "## Giỏ hàng hôm nay", "| Akira | 2PN | 10 | 2,8 tỷ | 3,7 tỷ |", "## 28/11/2026", "Phạm Thành duyệt"} {
		if !strings.Contains(v.MD, want) {
			t.Errorf("file lacks %q\n%s", want, v.MD)
		}
	}
	if strings.Contains(v.MD, "Một mục lạ") {
		t.Error("an unknown section reached the file")
	}
}

// HS Studio reads dd/mm/yyyy as a journal day: no full date anywhere else.
func TestFullDatesOnlyInJournalHeadings(t *testing.T) {
	f := newFixture(t)
	_, _, _ = f.doc.AddNews(context.Background(), []NewsItem{goodNews("https://vnexpress.net/lai-suat-1")})
	v := approve(t, f)
	full := regexp.MustCompile(`\b\d{2}/\d{2}/\d{4}\b`)
	for _, l := range strings.Split(v.MD, "\n") {
		if full.MatchString(l) && !regexp.MustCompile(`^## \d{2}/\d{2}/\d{4}$`).MatchString(l) {
			t.Errorf("full date outside a journal heading: %q", l)
		}
	}
}

func TestNothingNewMeansNothingToApproveAndNoMessage(t *testing.T) {
	f := newFixture(t)
	approve(t, f)
	f.now = time.Date(2026, 11, 29, 6, 0, 0, 0, zone)
	f.doc.Morning(context.Background())
	if len(f.sent) != 0 {
		t.Fatalf("sent on a day with nothing new: %v", f.sent)
	}
	if _, err := f.doc.Approve(context.Background(), "HS0001", "x"); !errors.Is(err, ErrNoDraft) && !errors.Is(err, ErrNothingNew) {
		t.Fatalf("approve with nothing new: %v", err)
	}
}

func TestCartMovesAreInTheJournal(t *testing.T) {
	f := newFixture(t)
	approve(t, f)
	f.now = f.now.AddDate(0, 0, 1)
	f.units = units(7, 4)
	dr, err := f.doc.Build(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(dr.Lines, "\n")
	for _, want := range []string{"còn 11 căn đang chào bán (bản trước 14)", "Akira, 2PN: 10 → 7 căn."} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	v, err := f.doc.Approve(context.Background(), "HS0001", "Phạm Thành")
	if err != nil || v.No != 2 || !strings.Contains(v.MD, "## 29/11/2026") || !strings.Contains(v.MD, "## 28/11/2026") {
		t.Fatalf("second version: %v\n%s", err, v.MD)
	}
}

func TestChangedFiguresAreSpelledOut(t *testing.T) {
	f := newFixture(t)
	approve(t, f)
	err := f.doc.SetSection(context.Background(), "Số liệu chuẩn",
		"- Nhận nhà: Quý I/2028 (dự kiến).\n- Diện tích đất dự án: 10.141 m².\n- Ưu đãi thanh toán nhanh: lên tới 14,25% trên phần thanh toán sớm, tương đương khoảng 13,11% giá căn.")
	if err != nil {
		t.Fatal(err)
	}
	dr, err := f.doc.Build(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(dr.Added) != 1 || len(dr.Removed) != 0 || dr.Changed[0] != SectionFigures {
		t.Fatalf("diff: %+v", dr)
	}
	st, _ := f.doc.Status(context.Background())
	msg := DraftText("vi", dr, st.Approved)
	if !strings.Contains(msg, "⚠️ Số liệu chuẩn đổi") || !strings.Contains(msg, "+ Ưu đãi thanh toán nhanh") {
		t.Fatalf("message:\n%s", msg)
	}
	if f.doc.Served().No != 1 {
		t.Fatal("an unapproved change was served")
	}
}

func TestSectionHeadingsAreKeptBelowTheFiles(t *testing.T) {
	got := CleanSection("# Lớn\n## 20/11/2026\n### Giữ\ntext")
	if got != "### Lớn\n### 20/11/2026\n### Giữ\ntext" {
		t.Fatalf("got %q", got)
	}
}

func TestBannedWordsWarnOutsideTheDoNotSayList(t *testing.T) {
	f := newFixture(t)
	if err := f.doc.SetSection(context.Background(), "Thẻ dự án", "- Hoa hồng cho đại lý 2%."); err != nil {
		t.Fatal(err)
	}
	dr, err := f.doc.Build(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(dr.Warnings) != 1 || dr.Warnings[0] != "banned|Thẻ dự án|hoa hong" {
		t.Fatalf("warnings: %v", dr.Warnings)
	}
}

func goodNews(link string) NewsItem {
	return NewsItem{
		Topic: "lai-suat", Title: "Lãi suất vay mua nhà giảm nhẹ cuối năm",
		Summary: "Nhiều ngân hàng giảm lãi suất vay mua nhà ưu đãi xuống quanh 6–7%/năm trong tháng 11.",
		Source:  "VnExpress", URL: link, Date: "2026-11-26",
	}
}

func TestNewsChecks(t *testing.T) {
	now := time.Date(2026, 11, 28, 5, 0, 0, 0, zone)
	if _, why := CheckNews(goodNews("https://vnexpress.net/a"), now); why != "" {
		t.Fatalf("good item refused: %s", why)
	}
	cases := map[string]func(*NewsItem){
		"facebook": func(n *NewsItem) { n.URL = "https://www.facebook.com/groups/bds/posts/1" },
		"old":      func(n *NewsItem) { n.Date = "2026-09-01" },
		"future":   func(n *NewsItem) { n.Date = "2026-12-05" },
		"phone":    func(n *NewsItem) { n.Summary += " Gọi 0912 345 678." },
		"promise":  func(n *NewsItem) { n.Summary = "Chủ đầu tư cam kết lợi nhuận 12% một năm cho người mua." },
		"no url":   func(n *NewsItem) { n.URL = "vnexpress.net" },
		"short":    func(n *NewsItem) { n.Summary = "Giảm." },
	}
	for name, mod := range cases {
		it := goodNews("https://vnexpress.net/a")
		mod(&it)
		if _, why := CheckNews(it, now); why == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNewsDuplicatesAndDailyCap(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	added, refused, err := f.doc.AddNews(ctx, []NewsItem{goodNews("https://vnexpress.net/a?utm_source=x"), goodNews("https://www.vnexpress.net/a/")})
	if err != nil || len(added) != 1 || len(refused) != 1 {
		t.Fatalf("duplicate: added %d refused %v err %v", len(added), refused, err)
	}
	var many []NewsItem
	for i := range MaxNewsPerDay + 2 {
		many = append(many, goodNews("https://cafef.vn/tin-"+string(rune('a'+i))))
	}
	added, refused, _ = f.doc.AddNews(ctx, many)
	if len(added) != MaxNewsPerDay-1 || len(refused) != 3 {
		t.Fatalf("cap: added %d refused %d", len(added), len(refused))
	}
	n, err := f.doc.RemoveNews(ctx, "https://vnexpress.net/a")
	if err != nil || n.Source != "VnExpress" {
		t.Fatalf("remove: %v", err)
	}
}

func TestMorningSendsOnceInItsWindowAndRetriesAFailedSend(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.now = time.Date(2026, 11, 28, 5, 59, 0, 0, zone)
	f.doc.Morning(ctx)
	if len(f.sent) != 0 {
		t.Fatal("sent before 06:00")
	}
	f.now = f.now.Add(time.Minute)
	f.fail = errors.New("zalo down")
	f.doc.Morning(ctx)
	f.fail = nil
	f.now = f.now.Add(time.Minute)
	f.doc.Morning(ctx)
	f.now = f.now.Add(time.Minute)
	f.doc.Morning(ctx)
	if len(f.sent) != 1 || !strings.HasPrefix(f.sent[0], "HS0001: 📄 **Tài liệu A&K cho HS Studio** · bản nháp 28/11") {
		t.Fatalf("sent: %v", f.sent)
	}
	st, _ := f.doc.Status(ctx)
	if st.Draft == nil || st.Draft.SentAt == nil {
		t.Fatal("the draft is not marked sent")
	}
	// After a restart in the afternoon nothing goes out.
	g := newFixture(t)
	g.now = time.Date(2026, 11, 28, 14, 0, 0, 0, zone)
	g.doc.Morning(ctx)
	if len(g.sent) != 0 {
		t.Fatal("sent in the afternoon")
	}
}

func TestApproveTakesLaterEditsButKeepsTheCartShown(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	approve(t, f)
	f.now = f.now.AddDate(0, 0, 1)
	f.units = units(9, 4)
	if _, err := f.doc.Build(ctx, true); err != nil {
		t.Fatal(err)
	}
	f.units = units(1, 1) // the cart moves after the owner was shown the draft
	if err := f.doc.SetSection(ctx, "Pháp lý", "- Giấy phép xây dựng số 2294.\n- Thông báo đủ điều kiện bán đợt 2."); err != nil {
		t.Fatal(err)
	}
	v, err := f.doc.Approve(ctx, "HS0001", "Phạm Thành")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v.MD, "| Akira | 2PN | 9 |") || !strings.Contains(v.MD, "đủ điều kiện bán đợt 2") {
		t.Fatalf("approved file:\n%s", v.MD)
	}
}
