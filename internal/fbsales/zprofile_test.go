package fbsales

import (
	"context"
	"testing"
	"time"
)

var zNow = time.Date(2026, 12, 11, 10, 40, 0, 0, time.FixedZone("ICT", 7*3600))

func zIn(thread, phone string, msgs ...string) ZInput {
	return ZInput{
		ThreadID: thread, UID: thread, Name: "Thạch Thủy",
		ThreadLink:       "https://business.facebook.com/latest/inbox/all?asset_id=310948635434048&selected_item_id=" + thread + "&thread_type=FB_MESSAGE",
		FBLink:           "https://www.facebook.com/profile.php?id=" + thread,
		Phone:            phone,
		CustomerMessages: msgs,
		At:               zNow.Add(-5 * time.Minute),
	}
}

func TestZProfileNewCustomerReportedOnceThenWithNumber(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	out, err := s.IngestZProfile(ctx, "p1", zIn("61592996250140", "", "Cho em xin bảng giá"), zNow)
	if err != nil {
		t.Fatal(err)
	}
	if out.Report != ZReportLink || out.PSID != "zp_61592996250140" || out.Merged {
		t.Fatalf("first sight: %+v", out)
	}
	if err := s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow); err != nil {
		t.Fatal(err)
	}
	// zProfile polls: the same conversation again says nothing new.
	if out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", "", "Cho em xin bảng giá"), zNow); out.Report != "" {
		t.Fatalf("repeat: %q", out.Report)
	}
	// The customer writes the number: reported, as given by the customer.
	out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586", "Cho em xin bảng giá", "số chị 0937 595 586"), zNow)
	if out.Report != ZReportPhone || out.Conv.Phone != "0937595586" || out.Conv.PhoneSource != PhoneFromCustomer {
		t.Fatalf("with number: %+v %+v", out, out.Conv)
	}
	_ = s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow)
	c, _ := s.Get(ctx, "p1", out.PSID)
	if c.ReportedAt.IsZero() || c.LinkReportedAt.IsZero() || !c.Reported {
		t.Fatalf("report times not kept: %+v", c)
	}
	if out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586"), zNow); out.Report != "" {
		t.Fatalf("number again: %q", out.Report)
	}
}

func TestZProfileMergesIntoTheBotCustomerByPastedLink(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	_, _ = s.Update(ctx, "p1", "26500675352885267", func(c *Conversation) error {
		c.Name, c.Source, c.FBUserID = "Thạch Thủy", "ad", "61592996250140"
		c.FirstCustomerAt, c.LastCustomerAt = zNow.Add(-time.Hour), zNow.Add(-time.Hour)
		return nil
	})
	// zProfile found a number the customer never wrote: reported, but the
	// bot keeps chasing for the customer's own.
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586", "Giá bao nhiêu"), zNow)
	if !out.Merged || out.PSID != "26500675352885267" || out.Report != ZReportPhone {
		t.Fatalf("merge: %+v", out)
	}
	if out.Conv.Phone != "" || out.Conv.ZPhone != "0937595586" || out.Conv.PhoneSource != PhoneFromZProfile {
		t.Fatalf("looked-up number must not stop the chase: %+v", out.Conv)
	}
	if z, _ := s.Get(ctx, "p1", "zp_61592996250140"); z != nil {
		t.Fatal("a separate zProfile record was made")
	}
}

func TestZProfileNumberTheBotAlreadyReportedIsNotReportedAgain(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	_, _ = s.Update(ctx, "p1", "111", func(c *Conversation) error {
		c.Name, c.Phone, c.Reported, c.ReportedAt = "Lan", "0937595586", true, zNow.Add(-time.Hour)
		return nil
	})
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586"), zNow)
	if out.Report != "" || !out.Merged || out.PSID != "111" {
		t.Fatalf("got %+v", out)
	}
}

func TestZProfileRecordFoldsIntoTheBotCustomerLater(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", ""), zNow)
	_ = s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow)
	// Staff paste the customer's link on the bot's record afterwards.
	_, _ = s.Update(ctx, "p1", "222", func(c *Conversation) error {
		c.Name, c.FBUserID = "Thạch Thủy", "61592996250140"
		return nil
	})
	out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", ""), zNow)
	if out.PSID != "222" || !out.Merged || out.Report != "" {
		t.Fatalf("fold: %+v", out)
	}
	if z, _ := s.Get(ctx, "p1", "zp_61592996250140"); z != nil {
		t.Fatal("zProfile record not folded")
	}
	if c, _ := s.Get(ctx, "p1", "222"); c.LinkReportedAt.IsZero() || c.ZThreadID != "61592996250140" {
		t.Fatalf("fold lost the report time: %+v", c)
	}
}

func TestZProfileCustomerBackAfterAMonth(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	old := zIn("61592996250140", "0937595586", "0937595586")
	old.At = zNow.Add(-40 * 24 * time.Hour)
	out, _ := s.IngestZProfile(ctx, "p1", old, zNow.Add(-40*24*time.Hour))
	_ = s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow.Add(-40*24*time.Hour))
	out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586", "Còn căn không em"), zNow)
	if out.Report != ZReportReturned || out.ReportedBefore.IsZero() {
		t.Fatalf("back: %+v", out)
	}
	_ = s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow)
	if out, _ = s.IngestZProfile(ctx, "p1", zIn("61592996250140", "0937595586", "Còn căn không em"), zNow); out.Report != "" {
		t.Fatalf("back twice: %q", out.Report)
	}
}

func TestZProfileSameNameIsOnlyFlagged(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	_, _ = s.Update(ctx, "p1", "333", func(c *Conversation) error {
		c.Name = "Thạch Thủy"
		c.FirstCustomerAt, c.LastCustomerAt = zNow.Add(-8*time.Minute), zNow.Add(-8*time.Minute)
		return nil
	})
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", ""), zNow)
	if out.Merged || out.PSID != "zp_61592996250140" || out.MaybeSame != "333" || out.Report != ZReportLink {
		t.Fatalf("got %+v", out)
	}
}

func TestZProfileRecordsAreNeverChased(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", ""), zNow)
	r := DefaultRules(time.FixedZone("ICT", 7*3600))
	if r.Chasing(out.Conv) || !r.NextChase(out.Conv, zNow).IsZero() {
		t.Fatal("a zProfile-only customer must never be written to by the bot")
	}
	if got := ZPageID(zIn("1", "").ThreadLink); got != "310948635434048" {
		t.Fatalf("page from link: %q", got)
	}
}

func TestZProfileMergesBySameNameAndThePagesExactMessage(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	chase := "Cuối tuần này, chị Trà muốn tìm hiểu gói thanh toán A&K Tower thì gọi em Thành 0904808000 nhé ạ."
	_, _ = s.Update(ctx, "p1", "41489235357342238", func(c *Conversation) error {
		c.Name, c.Source = "Ngọc Trà", "ad"
		c.FirstCustomerAt, c.LastCustomerAt = zNow.Add(-6*24*time.Hour), zNow.Add(-6*24*time.Hour)
		c.Note("Khách", "Giá bao nhiêu")
		c.Note("Bot", "**"+chase+"**")
		return nil
	})
	in := zIn("100026033236805", "")
	in.Name, in.PageLastMessage = "Ngọc Trà", chase
	out, _ := s.IngestZProfile(ctx, "p1", in, zNow)
	if !out.Merged || out.PSID != "41489235357342238" || out.Report != ZReportLink {
		t.Fatalf("got %+v", out)
	}
	// A record made before this rule folds in on the next delivery.
	s2 := NewStore(&mapKV{})
	_, _ = s2.Update(ctx, "p1", "zp_100026033236805", func(c *Conversation) error {
		c.Name, c.ZThreadID, c.LinkReportedAt = "Ngọc Trà", "100026033236805", zNow.Add(-time.Hour)
		return nil
	})
	_, _ = s2.Update(ctx, "p1", "41489235357342238", func(c *Conversation) error {
		c.Name = "Ngọc Trà"
		c.Note("Bot", chase)
		return nil
	})
	out, _ = s2.IngestZProfile(ctx, "p1", in, zNow)
	if out.PSID != "41489235357342238" || out.Report != "" {
		t.Fatalf("fold: %+v", out)
	}
	if z, _ := s2.Get(ctx, "p1", "zp_100026033236805"); z != nil {
		t.Fatal("not folded")
	}
	// A short, common page message identifies nobody.
	in.PageLastMessage = "Dạ em gửi chị ạ"
	s3 := NewStore(&mapKV{})
	_, _ = s3.Update(ctx, "p1", "9", func(c *Conversation) error {
		c.Name = "Ngọc Trà"
		c.Note("Bot", "Dạ em gửi chị ạ")
		return nil
	})
	if out, _ = s3.IngestZProfile(ctx, "p1", in, zNow); out.Merged {
		t.Fatal("merged on a short message")
	}
}

// The table keeps zProfile's customers: they have no Messenger times, and
// the 30-day clean-up must not take them.
func TestZProfileCustomersSurviveTheListCleanUp(t *testing.T) {
	ctx := context.Background()
	s := NewStore(&mapKV{})
	out, _ := s.IngestZProfile(ctx, "p1", zIn("61592996250140", ""), zNow)
	_ = s.MarkZReported(ctx, "p1", out.PSID, out.Report, zNow)
	list, _ := s.List(ctx, "p1", zNow.Add(time.Minute))
	if len(list) != 1 {
		t.Fatalf("listed %d", len(list))
	}
	if list, _ = s.List(ctx, "p1", zNow.Add(60*24*time.Hour)); len(list) != 1 {
		t.Fatal("gone before a customer could come back")
	}
	if list, _ = s.List(ctx, "p1", zNow.Add(200*24*time.Hour)); len(list) != 0 {
		t.Fatal("kept for ever")
	}
}
