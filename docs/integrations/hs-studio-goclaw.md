# HS Studio → GoClaw (bot Khởi Tâm): báo video xuất bản

Khi một video **xuất bản cuối**, HS Studio đưa video và kịch bản lên Google Drive rồi gọi webhook của GoClaw. Bot Khởi Tâm nhắn link thư mục Drive cho người đứng tên video qua Zalo. Người nhận được tìm theo **mã nhân sự**. Tài liệu gốc của HS Studio (bên gửi) do HS Studio giữ; tài liệu này mô tả phía GoClaw (bên nhận).

## 1. Đường nhận

| | |
|---|---|
| URL công khai | `https://api.hsholding.vn/v1/integrations/hs-studio/webhook` |
| Cloudflare Tunnel | route `api.hsholding.vn`, Path `^/v1/integrations/hs-studio/webhook$` → `HTTP localhost:18790`, **đặt trên** `*.hsholding.vn` (cùng cách với đường Ant CRM) |
| Khoá | `GOCLAW_HS_STUDIO_WEBHOOK_KEY` trong `.env` của gateway. Quản trị HS Studio nhập cùng khoá ở Quản trị › Tự động hoá |
| Người nhận báo lỗi | `GOCLAW_HS_STUDIO_ADMIN` = mã nhân sự (đang là HS0001) |

Mỗi lượt gửi phải có **cả hai**: `Authorization: Bearer <khoá>` và `X-HS-Ky: sha256=<HMAC-SHA256(khoá, thân thô)>`. Thiếu hay sai một trong hai thì trả 401, và câu trả lời không nói sai chỗ nào. Gateway chưa có khoá thì trả 503.

## 2. Gateway làm gì

| `su_kien` | Việc |
|---|---|
| `xuat-xong` | Nhắn người đứng tên video: tin có link thư mục, sau đó một tin "Gợi ý đăng bài" (tiêu đề bìa, TikTok, Facebook, bình luận ghim) |
| `loi` | Báo người nhận báo lỗi |
| `thu` | Báo người nhận báo lỗi "webhook đã nối xong" |
| `nhap-xong` và loại khác | Trả 200, không làm gì (link trang duyệt chỉ mở được trong mạng công ty) |

Mẫu tin gửi nhân sự:

```
🎬 Video «<tiêu đề>» đã xuất bản cuối (bản 2).
📁 Thư mục hôm nay (video + kịch bản): <link thư mục>
```

Từ video thứ hai trong cùng thư mục ngày: `🎬 Thêm video mới vào thư mục hôm nay: «<tiêu đề>».` kèm link. Dòng `(bản N)` chỉ hiện khi `phien_ban` lớn hơn 1.

**Tìm người nhận**
- Có `ma_nhan_su` thì chỉ dùng mã đó. Mã không thuộc nhân sự hiện tại thì báo người nhận báo lỗi, **không** đoán theo tên.
- Không có mã: dùng `ten_hien`, rồi `ten_dang_nhap`. Tên phải khớp **đúng một** nhân sự (không dấu, khớp trọn từ). Khớp hai người trở lên thì dừng và báo người nhận báo lỗi. Gửi theo tên thì cũng nhắc người nhận báo lỗi nhập mã trong HS Studio.
- "Nhân sự hiện tại" là người trong danh bạ có cấp bậc, không phải người ngoài, không phải `nghi-viec`.

**Khi không gửi được**
- Người chưa nối nick Zalo hoặc chưa từng nhắn nick bot: báo người nhận báo lỗi, kèm link thư mục để chuyển tay.
- Drive lỗi, hoặc `drive` là `null`: gửi nhân sự `loi_nhan` (link tải nội bộ, chỉ mở trong mạng công ty, hết hạn sau 3 ngày) và báo người nhận báo lỗi lý do.
- Chỉ link bắt đầu bằng `https://drive.google.com/` hoặc `https://docs.google.com/` mới được coi là link Drive.

## 3. Trả lời, gửi lại, chống trùng

- Gateway làm xong việc rồi mới trả lời (giới hạn 20 giây, HS Studio chờ 30 giây).
- Chưa gửi được gì vì lỗi tạm thời (Zalo mất kết nối, hàng đợi gửi đầy, không đọc được danh bạ): trả 503 và bỏ dấu đã nhận, để lượt gửi lại của HS Studio (sau 1, 5, 15, 60, 180 phút) được xử lý. Không cần cơ chế khôi phục riêng.
- Chống trùng bằng sổ `antcrm_webhook_deliveries`, dùng chung với Ant CRM, khoá có tiền tố `hs-studio:`: `hs-studio:<ma_su_kien>`. Sự kiện `thu` không có mã thì dùng `hs-studio:body:<sha256 thân>`. Thư mục đã báo dùng `hs-studio:thu-muc:<link>`. Các dòng này không lưu thân, nên bộ khôi phục của Ant CRM không bao giờ nhặt. Sổ giữ 30 ngày.
- Chữ ký của HS Studio không kèm giờ, nên gateway từ chối sự kiện có `luc` cũ hơn 7 ngày hoặc sớm hơn giờ máy quá 1 giờ (400). Trong 7 ngày, lượt gửi lặp lại bị sổ chặn.

## 3b. Tài liệu A&K cho HS Studio kéo về (từ 27/11/2026)

Chiều ngược lại: HS Studio kéo tài liệu dự án A&K Tower từ gateway, nạp vào ô "Tài liệu dự án (.md)" của nó. Đặc tả gửi agent HS Studio: `.File_Thanh/hs-studio-keo-kien-thuc-tu-khoi-tam.md`.

| Mục | Giá trị |
|---|---|
| Đường | `GET /v1/integrations/hs-studio/kien-thuc/{slug}` (slug mặc định: `a-k`, `ak`, `ak-tower`, `a-k-tower`, `aktower`) |
| Khoá | Cùng `GOCLAW_HS_STUDIO_WEBHOOK_KEY`, gửi dạng `Authorization: Bearer`; thân trả về ký `X-HS-Ky` |
| Trả lời | `200` bản đã duyệt (`ETag`, `X-KT-Ban`, `X-KT-Duyet`); `304` không đổi; `401` sai khoá; `404` slug lạ; `503` chưa có bản duyệt |
| Cloudflare | Thêm path `kien-thuc` vào route: `^/v1/integrations/hs-studio/(webhook\|kien-thuc/.*)$` |
| Bật | `GOCLAW_HS_STUDIO_DOC=on`, `GOCLAW_HS_STUDIO_DOC_SEED=<file phần gốc>`, người duyệt `GOCLAW_HS_STUDIO_DOC_OWNER` (mặc định `GOCLAW_HS_STUDIO_ADMIN`) |

Mỗi ngày: 05:00 lịch chạy quét tin (skill `tin-thi-truong-ak`, nộp bằng `hs_studio_doc add_news`); 06:00 máy ghép bản nháp (phần gốc + giỏ hàng + tin chưa duyệt) và nhắn riêng anh Thành; anh trả "duyệt" thì thành bản chính thức. Chỉ bản đã duyệt mới ra khỏi gateway. Mã: `internal/hsstudio/kienthuc/`, `internal/http/hsstudio_kienthuc.go`, `internal/tools/hs_studio_doc_tool.go`, `cmd/gateway_hs_studio_doc.go`.

## 4. Mã nguồn

- `internal/hsstudio/`: kiểm khoá và chữ ký, đọc sự kiện, tìm người, soạn tin.
- `internal/http/hsstudio_webhook.go`: đường nhận.
- `cmd/gateway_hs_studio.go`: nối với kênh Zalo `zalo_personal` đầu tiên (nick Khởi Tâm) và danh bạ.

Surface parity: Web UI N/A (không có màn hình cấu hình, hai biến môi trường là đủ). CLI N/A. API contract: chỉ có đường nhận này, mô tả ở trên.

## 5. Nhật ký quyết định

| Ngày | Quyết định |
|---|---|
| 26/11/2026 | Anh Thành: có gửi "Gợi ý đăng bài"; lỗi báo anh Thành; bot Khởi Tâm gửi. Chưa bật `nhap-xong` vì link duyệt chỉ mở trong công ty (đề nghị của GoClaw, chưa được anh Thành chốt). |
