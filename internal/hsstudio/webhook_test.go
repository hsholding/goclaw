package hsstudio

import (
	"errors"
	"testing"
	"time"
)

// docExample is the published-video delivery from HS Studio's own document
// (26/11/2026), trimmed only where the document itself trimmed it.
const docExample = `{
  "ma_su_kien": "20261126-133905-a1b2c3",
  "su_kien": "xuat-xong",
  "luc": "2026-11-26T14:26:20+0700",
  "nguoi": {"ten_dang_nhap": "mai", "ten_hien": "Mai", "ma_nhan_su": "HS0008"},
  "viec": {
    "ma": "20261126-lai-vay-ha-nhiet-cach-khoa-rui-ro-36-tha-5319",
    "tieu_de": "Lãi vay hạ nhiệt: Cách khóa rủi ro 36 tháng ở A&K Tower",
    "du_an": "A&K", "giay": 77, "so_cau": 12, "phien_ban": 2,
    "trang": "http://192.168.5.26:8800/#job/20261126-lai-vay-ha-nhiet-cach-khoa-rui-ro-36-tha-5319",
    "tai_video": "http://192.168.5.26:8800/api/ket-noi/tai/x/cuoi.mp4?han=1&k=2",
    "tao_tu": "ai-de-xuat"
  },
  "ai_soat": {"diem": null, "can_xem": 0},
  "tu_duyet": {"bat": false, "dat": false, "da_duyet": false, "ly_do": [], "hen": null},
  "goi_dang": {
    "tiktok": {"caption": "Lãi vay hạ nhiệt nhưng vẫn sợ thả nổi?", "hashtag": ["#AKTower", "#VayMuaNha"]},
    "facebook": {"caption": "Báo đăng lãi vay hạ nhiệt…\nNhắn Mai nhé!", "hashtag": ["#AKTower"]},
    "binh_luan_ghim": "Anh chị đang có sẵn khoảng bao nhiêu vốn tự có?",
    "tieu_de_bia": "KHÓA RỦI RO VAY 36 THÁNG Ở A&K"
  },
  "loi": null,
  "drive": {
    "thu_muc": "https://drive.google.com/drive/folders/1jb_6R-7rxTj9M4Lcdq6QLZ13X2AbH_hG",
    "thu_muc_ten": "Mai Hoàn thiện 26.11.2026",
    "video": "https://drive.google.com/file/d/1tDUMKHYZzW9s4jR9DaGRM9aC0Szg38wq/view?usp=drivesdk",
    "kich_ban": "https://docs.google.com/document/d/1tnYQn4H7yfa9ikbD3ur2RdE_ppKKWGwS/edit?usp=drivesdk"
  },
  "loi_nhan": "Video «Lãi vay hạ nhiệt: Cách khóa rủi ro 36 tháng ở A&K Tower» của Mai đã xuất bản cuối. Thư mục Google Drive (video + kịch bản): https://drive.google.com/drive/folders/1jb_6R-7rxTj9M4Lcdq6QLZ13X2AbH_hG"
}`

func TestTheDocumentsExampleReadsAsExpected(t *testing.T) {
	ev, err := Parse([]byte(docExample))
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID != "20261126-133905-a1b2c3" || ev.Kind != EventPublished || ev.Person.Code != "HS0008" {
		t.Fatalf("event read wrong: %+v", ev)
	}
	if ev.Video.Version != 2 || ev.Drive == nil || driveFolder(ev) == "" || ev.Post == nil || ev.Post.TikTok == nil {
		t.Fatalf("video, drive or post kit read wrong: %+v", ev)
	}
	at, err := ev.Time()
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 26, 7, 26, 20, 0, time.UTC)
	if !at.Equal(want) {
		t.Fatalf("time = %v, want %v", at, want)
	}
}

func TestTimeAlsoReadsRFC3339(t *testing.T) {
	ev := &Event{At: "2026-11-26T15:00:00+07:00"}
	if _, err := ev.Time(); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Event{At: "hôm qua"}).Time(); err == nil {
		t.Fatal("an unreadable time was accepted")
	}
}

func TestVerifyNeedsBothTheBearerKeyAndTheSignature(t *testing.T) {
	const key = "khoa-chung"
	body := []byte(docExample)
	sig := Sign(key, body)

	if err := Verify(key, "Bearer "+key, sig, body); err != nil {
		t.Fatalf("a correct delivery was refused: %v", err)
	}
	if err := Verify(key, "bearer "+key, sig, body); err != nil {
		t.Fatalf("the scheme's case should not matter: %v", err)
	}
	cases := []struct {
		name      string
		key, auth string
		sig       string
		body      []byte
		want      error
	}{
		{"no key configured", "", "Bearer x", sig, body, ErrNoKey},
		{"no authorization", key, "", sig, body, ErrBadAuth},
		{"wrong bearer", key, "Bearer khac", sig, body, ErrBadAuth},
		{"key not as bearer", key, "Basic " + key, sig, body, ErrBadAuth},
		{"no signature", key, "Bearer " + key, "", body, ErrBadSignature},
		{"body changed after signing", key, "Bearer " + key, sig, []byte(docExample + " "), ErrBadSignature},
		{"signed with another key", key, "Bearer " + key, Sign("khac", body), body, ErrBadSignature},
	}
	for _, c := range cases {
		if err := Verify(c.key, c.auth, c.sig, c.body); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestSignMatchesTheDocumentsRecipe(t *testing.T) {
	// HMAC-SHA256("key", "The quick brown fox jumps over the lazy dog").
	got := Sign("key", []byte("The quick brown fox jumps over the lazy dog"))
	want := "sha256=f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"
	if got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}
