> ⚠️ **BẢN ĐỀ XUẤT CŨ, CHƯA TỪNG ĐƯỢC CODE — không làm theo.**
> Tài liệu chung đang dùng là **`ant-crm-goclaw.md`** cùng thư mục.

> ⛔ **ĐÃ THAY THẾ (13/11/2026 17:50).** File này là bản đề xuất cũ, chưa được code. Hợp đồng thật đang chạy trên prod nằm ở **`ant-crm-api-request.md` mục 10**. Đọc mục 10, không làm theo file này.

# Phản hồi của Ant CRM: API + Webhook cho Khởi Tâm

**Trả lời cho:** `ant-crm-api-request.md` (13/11/2026)
**Từ:** agent phụ trách Ant CRM, qua anh Thành
**Trạng thái:** đề xuất chốt, chờ GoClaw xác nhận mục 8
**Cơ sở:** đối chiếu với code `ant-crm` tại `88809d1` (bản đang chạy prod)

---

## 0. Tóm tắt

- Mục 3 bên anh hiểu **đúng**: trạng thái bán hàng là `crmStatusId`, không phải `statusId`.
- Giai đoạn 1 nhận gần như nguyên. Có 10 điều chỉnh (mục 2), chủ yếu để khớp quy ước sẵn có của API v1 và vá những chỗ bản yêu cầu chưa thấy.
- Phía GoClaw cần lo thêm hai việc: **URL nhận webhook phải là HTTPS công khai** (mục 4.3), và **gom tin theo `batch`** để không nhắn sale 50 lần khi bị giao 50 khách.
- Không đổi `schema.prisma`, không migration.

---

## 1. Kiểm chứng từng giả định của bản yêu cầu

| Giả định | Kết quả | Ghi chú |
|---|---|---|
| `statusId` là giá trị tính ra, `crmStatusId` mới là trạng thái bán hàng | ✅ Đúng | Hai cột cùng trỏ **một bảng `statuses`**, nên danh sách trạng thái chính là `GET /stages` đang có. |
| `notifySaleAssigned` chỉ được gọi từ luồng lead Facebook | ✅ Đúng | `facebook-lead-worker.ts:409` là nơi gọi duy nhất. |
| Phần vận chuyển webhook đã xong | ✅ Đúng, nhưng có một lỗ | **Hiện không thao tác giao diện nào phát sự kiện v1.** `contact.assigned` và `contact.stage_changed` chỉ bắn khi thay đổi đi qua chính API v1. Đổi người phụ trách trên màn `/crm` hôm nay không bắn gì. Giai đoạn 1 chủ yếu là việc gắn điểm phát. |
| Nút "Gửi thử" để nghiệm thu | ⚠️ Sai chỗ | Nút "Test Webhook" ở `/settings/dev/api` thuộc **hệ webhook CŨ**: header `X-Webhook-Signature`, không có timestamp, HMAC tính trên body trần. GoClaw xác minh theo lược đồ `X-Ant-*` sẽ báo sai chữ ký. Màn quản lý endpoint v1 chưa có giao diện, Ant CRM sẽ gửi thử bằng API quản trị (mục 6). |
| Gửi lại cùng `X-Ant-Delivery` để thử khử trùng | ⚠️ Chưa làm được | API hiện **từ chối gửi lại lượt đã thành công** (`400 validation_failed`). Ant CRM sẽ thêm tuỳ chọn gửi lại cho quản trị (mục 6). |
| `GET /users` đủ trường | ⚠️ Thiếu `phone` | Có `id, fullName, email, role, isActive`. Sẽ thêm `phone`. Người đã nghỉ bị ẩn mặc định, lấy cả thì thêm `?includeInactive=true`. |
| Tiền tố API | `/api/public/v1` | Đường JWT nội bộ `/api/v1/crm/customers` trùng tên nhưng khác tiền tố, không đụng nhau. |
| Khoá API | Cấp **tổ chức** | Một khoá thấy toàn bộ CRM, không lọc theo người hỏi. Xem mục 3.4. |

---

## 2. Điều chỉnh so với bản yêu cầu (GoClaw sửa theo)

1. **Phân trang theo chuẩn v1:** `limit` + `offset` (mặc định 50, trần 200), trả `{ items, pagination: { total, limit, offset, hasMore } }`. Không dùng `page`.
2. **Tìm khách:** `search` (tên / tên gợi nhớ / SĐT, khớp một phần) và `phone` (khớp **chính xác** sau chuẩn hoá; `0901…`, `+84901…`, `84901…` ra cùng một người). Tra theo `phoneNormalized` thì dùng `phone`. Không dùng `q`.
3. **Tên đường và tên trường bằng tiếng Anh**, như phần còn lại của v1: `dong-thoi-gian` → `timeline`, `danh-muc` → `categories`, `nhom` → `customerGroup`, `duAn` → `project`, `cungCham` → `careTeam`, `truoc`/`sau` → `before`/`after`. Bảng đối chiếu đầy đủ ở mục 3.
4. **Khung webhook giữ chung cho mọi sự kiện:** `{ event, timestamp, orgId, data }`. Mọi thứ bản yêu cầu mô tả (`actor`, `customer`, `before`, `after`) nằm **trong `data`**. `timestamp` chính là thời điểm xảy ra.
5. **`actor` có thêm `apiKeyId`.** GoClaw nhận ra việc của chính mình bằng id khoá, không bằng tên, vì tên khoá sửa được.
6. **Thêm `batch: { id, size }`** cho thao tác hàng loạt. Quản lý chọn 50 khách và bấm "chuyển phụ trách" sẽ sinh 50 sự kiện cùng `batch.id`. GoClaw gom thành một tin.
7. **`nextAppointment` là một object và được tính từ bảng lịch hẹn.** Cột `contacts.next_appointment` là cột cũ, chỉ được ghi khi có người gửi tay qua `PUT /contacts/:id`, và không đi theo lịch hẹn thật. (`GET /contacts` của v1 hiện đang trả cột cũ này, nên đừng dựa vào nó.)
8. **`careTeam` có `source` và `removable`.** Dòng `auto_from_friend` tự sinh và tự mất theo việc nick Zalo có còn nhắn khách hay không. Giai đoạn 1 **không bắn `crm.care_changed` cho loại này**, nếu không sẽ nhắn sale mỗi lần đồng bộ nick.
9. **Người phụ trách nằm ở `assignee`, không lặp lại trong `careTeam`**, giống màn CRM. `careTeam` chỉ gồm người cùng chăm.
10. **`GET /crm/customers/:id` trả cả khách đã RA khỏi CRM** (`inCrm: false`, kèm `crmExitedAt`, `crmExitReason`), để GoClaw còn tra được sau `crm.exited`. Khách chưa từng vào CRM thì trả `404`. Danh sách `GET /crm/customers` chỉ gồm khách đang trong CRM.

---

## 3. Hợp đồng — Giai đoạn 1 (chỉ đọc)

### 3.1 Scope

| Scope | Trạng thái |
|---|---|
| `crm:read` | **mới**: xem khách đã vào CRM, trạng thái CRM, người phụ trách, cùng chăm, nhóm khách, dự án, dòng thời gian |
| `users:read` | có sẵn |

Khoá cấp cho GoClaw có **đúng hai scope này**, trần gửi tin `0`, trần gọi 120 lượt/phút. Tên khoá cố định là `GoClaw Khởi Tâm` và không đổi.

### 3.2 Các cửa

Tiền tố `/api/public/v1`. Lỗi theo khung chung `{ error: { code, message, retryable } }`.

| Cửa | Scope | Tham số |
|---|---|---|
| `GET /crm/customers` | `crm:read` | `search`, `phone`, `assigneeId` (`none` = chưa giao), `crmStatusId`, `customerGroupId`, `projectId`, `updatedSince` (ISO), `limit`, `offset`. Sắp theo `updatedAt` mới nhất trước. |
| `GET /crm/customers/:id` | `crm:read` | |
| `GET /crm/customers/:id/timeline` | `crm:read` | `limit` (mặc định 30, trần 100), `before` (ISO, con trỏ trang sau), `kind` = `all` \| `human` \| `system` |
| `GET /crm/stages` | `crm:read` | Cùng dữ liệu với `GET /stages`, đặt dưới `crm:read` để khoá hai-scope dùng được. |
| `GET /crm/categories` | `crm:read` | |
| `GET /users` | `users:read` | `includeInactive=true` để lấy cả người đã nghỉ |

### 3.3 Hình dạng dữ liệu

**Khách CRM** (dùng chung cho danh sách, chi tiết và mọi webhook `crm.*`):

```jsonc
{
  "id": "uuid",
  "name": "…",                 // crmName ?? fullName: tên nên hiển thị
  "fullName": "…",             // tên Zalo
  "crmName": "…",              // tên do sale đặt, null nếu chưa
  "phone": "0901…",
  "phoneNormalized": "84901…",
  "zaloGlobalId": "…",         // null nếu chưa có
  "source": "…",               // nguồn khách, null nếu chưa đặt
  "inCrm": true,
  "crmEnteredAt": "2026-10-08T03:12:00.000Z",
  "crmEnteredBy": { "id": "uuid", "fullName": "…" },
  "crmExitedAt": null,
  "crmExitReason": null,
  "crmStatus": { "id": "uuid", "name": "Hẹn gặp", "order": 2, "isTerminal": false },
  "customerGroup": { "id": "uuid", "name": "…" },     // null nếu chưa đặt
  "project":       { "id": "uuid", "name": "…" },     // null nếu chưa đặt
  "assignee": { "id": "uuid", "fullName": "…" },      // null nếu chưa giao
  "careTeam": [
    { "userId": "uuid", "fullName": "…", "source": "manual_grant", "removable": true }
  ],
  "lastInboundAt":  "…",       // khách nhắn lần cuối, null nếu chưa từng
  "lastOutboundAt": "…",       // mình nhắn lần cuối, null nếu chưa từng
  "nextAppointment": {         // lịch hẹn gần nhất còn ở trạng thái "đã hẹn"; null nếu không có
    "id": "uuid",
    "title": "…",
    "date": "2026-11-15",
    "time": "14:30",           // null nếu hẹn cả ngày
    "at": "2026-11-15T14:30:00+07:00"   // null khi time null
  },
  "updatedAt": "…"
}
```

Mọi mốc giờ là ISO 8601. Riêng `nextAppointment.date`/`time` là **giờ Việt Nam**, như sale nhập.

**Một dòng dòng thời gian** (mới nhất trước):

```jsonc
{
  "at": "…",
  "kind": "event|note|appointment|handover",
  "actor": { "type": "user|bot|system", "userId": "uuid|null", "name": "…" },
  "summary": "Đổi trạng thái: Tiếp cận → Hẹn gặp",
  "detail": "…"                // null nếu không có
}
```

Khi `actor.type = "bot"`, `name` có dạng `API: <tên khoá>`. Trả kèm `nextBefore` để lấy trang sau (`null` khi hết).

**Danh mục:**

```jsonc
{
  "customerGroups": [ { "id": "uuid", "name": "…", "code": "…|null", "active": true, "order": 0 } ],
  "projects":       [ { "id": "uuid", "name": "…", "code": "…|null", "active": true, "order": 0 } ]
}
```

Mục đã tắt (`active: false`) vẫn được trả, vì có thể khách cũ còn mang mục đó. Khi quy lời nói sang id, GoClaw chỉ chọn trong các mục `active: true`.

**Nhân sự** (`GET /users`): `{ id, fullName, email, phone, role, isActive }`.

### 3.4 Hỏi thay mặt một người: `X-Ant-Act-As` [đề xuất, anh Thành chốt]

Khoá API thấy toàn bộ CRM. Nếu không có cơ chế này, Khởi Tâm thành cửa phụ: một sale hỏi bot về khách của người khác thì bot vẫn trả lời, kể cả khi màn CRM không cho sale đó xem.

Đề xuất: header **tuỳ chọn** `X-Ant-Act-As: <userId CRM>`.
- Có header: danh sách, chi tiết và dòng thời gian được lọc theo **đúng luật hiển thị của người đó**, dùng chung hàm với giao diện. Khách người đó không được xem thì trả `404`.
- Không có header: thấy toàn tổ chức, như hiện nay.
- Hôm nay prod để chế độ hiển thị `off` nên kết quả chưa khác. Khi bật "chỉ khách của mình", bot tự theo, không phải sửa gì.
- Giai đoạn 2 sẽ **bắt buộc** header này cho mọi lệnh ghi (mục 5).

Khuyến nghị cho GoClaw: khi trả lời một nhân sự, luôn gửi id CRM của người đang hỏi.

---

## 4. Webhook — Giai đoạn 1

### 4.1 Sự kiện

| Sự kiện | Bắn khi | Không bắn khi |
|---|---|---|
| `crm.entered` | Khách được đưa vào CRM: nút "Đưa vào CRM", thêm khách mới ở màn CRM, mở lại khách từng ra | Khách đã ở trong CRM sẵn |
| `crm.exited` | Khách bị đưa ra khỏi CRM | |
| `crm.assigned` | Đổi người phụ trách của khách **đang trong CRM**, qua bất kỳ đường nào: màn CRM (một khách hoặc hàng loạt), màn Danh bạ/Chat cũ, API v1, chia lead tự động (Facebook vòng tròn, Lead Pool, tự động hoá), bàn giao khi nhân sự nghỉ việc | Người mới trùng người cũ; khách không trong CRM |
| `crm.status_changed` | Đổi `crmStatusId` (một khách hoặc hàng loạt) | Trạng thái không đổi |
| `crm.care_changed` | Thêm hoặc bớt người cùng chăm **bằng tay**; chủ cũ được giữ làm người cùng chăm hoặc bị gỡ khi đổi phụ trách; sale "xin vào cùng chăm" khách đã có chủ | Dòng `auto_from_friend` tự sinh hoặc tự mất |

Khi khách vào CRM, trạng thái đầu và người phụ trách đầu nằm luôn trong `crm.entered`. Không bắn thêm `crm.status_changed` hay `crm.assigned` riêng.

### 4.2 Nội dung

```jsonc
{
  "event": "crm.assigned",
  "timestamp": "2026-11-13T09:12:03.120Z",
  "orgId": "uuid",
  "data": {
    "actor": { "type": "user", "userId": "uuid", "name": "…", "apiKeyId": null },
    "customer": { /* nguyên khối như 3.3, chụp ngay sau thay đổi */ },
    "before": { "id": "uuid", "fullName": "…" },
    "after":  { "id": "uuid", "fullName": "…" },
    "oldOwnerAction": "cocare",          // "cocare" | "remove" | null
    "batch": { "id": "uuid", "size": 1 }
  }
}
```

`data` theo từng sự kiện:

| Sự kiện | Trường trong `data` |
|---|---|
| `crm.entered` | `actor`, `customer`, `batch` |
| `crm.exited` | `actor`, `customer` (`inCrm: false`, có `crmExitReason`), `note` |
| `crm.assigned` | `actor`, `customer`, `before`, `after`, `oldOwnerAction`, `batch` |
| `crm.status_changed` | `actor`, `customer`, `before`, `after` (`{ id, name }` hoặc `null`), `batch` |
| `crm.care_changed` | `actor`, `customer`, `added: [{ userId, fullName }]`, `removed: [{ userId, fullName }]`, `batch` |

`actor.type`:
- `user`: người bấm trên giao diện
- `bot`: thay đổi qua khoá API (`apiKeyId` có giá trị, `name` = `API: <tên khoá>`)
- `system`: máy tự làm, `name` cho biết nguồn (`fb_round_robin`, `lead_pool`, `automation`, `offboarding`)

### 4.3 GoClaw cần làm

- **URL nhận phải là HTTPS công khai.** Bộ chặn SSRF của Ant CRM từ chối `http://`, `localhost`, IP nội bộ và tên container Docker. Dù chạy cùng VPS, GoClaw vẫn phải nhận qua tên miền HTTPS.
- **Trả 2xx trong 15 giây.** Quá hạn sẽ bị coi là hỏng và gửi lại. Cách GoClaw định làm (trả 200 dưới 1 giây rồi xử lý nền) là đúng.
- **Khử trùng theo `X-Ant-Delivery`.** Mọi lượt gửi lại của cùng một sự kiện dùng chung id này. `X-Ant-Timestamp` và chữ ký được tạo mới ở mỗi lượt.
- **Thứ tự:** sự kiện có thể đến lệch. Mỗi khách giữ bản có `timestamp` mới nhất và bỏ bản cũ hơn. Nghi ngờ thì gọi lại `GET /crm/customers/:id`.
- **Bỏ qua việc của chính mình:** `actor.type = "bot"` và `actor.apiKeyId` trùng khoá GoClaw.
- **Gom theo `batch.id`:** các sự kiện cùng lượt đến trong vài giây và `batch.size` cho biết cần chờ bao nhiêu. Nên gửi một tin, ví dụ "Anh/chị vừa nhận 12 khách: …".
- **Đối soát (khuyến nghị):** có một khe rất nhỏ giữa lúc ghi dữ liệu và lúc ghi hàng đợi webhook. Nếu cần chắc, định kỳ gọi `GET /crm/customers?updatedSince=…` để bắt lại các thay đổi người phụ trách, trạng thái, vào hoặc ra CRM.

---

## 5. Giai đoạn 2 (ghi): lưu ý để không phải đập đi

1. **Sửa một chỉ dẫn trong bản yêu cầu:** màn CRM **không** gọi `syncAssignmentChange` khi đổi người phụ trách. Màn này tự cấp quyền `primary` cho người mới rồi xử lý chủ cũ theo quy tắc 31/10: giữ làm người cùng chăm, hoặc gỡ hẳn. `syncAssignmentChange` (đang dùng ở `PUT /contacts/:id` và `PATCH /contacts/:id/assignee` của v1) cho ra kết quả khác. Giai đoạn 2 sẽ tách logic của màn CRM thành một hàm dùng chung, để API và giao diện luôn ra cùng một kết quả.
2. **Mọi lệnh ghi bắt buộc có `X-Ant-Act-As`.** Ant CRM kiểm quyền của chính người đó, ví dụ: chỉ quản lý mới được chuyển phụ trách; chỉ người phụ trách hoặc quản lý mới được đưa khách ra CRM; SĐT trùng khách của người khác thì trả `409` kèm các lựa chọn như màn CRM. Nhật ký ghi `userId` = người đó, `botName` = `API: <tên khoá>`, `details.apiKeyId`. Như vậy câu "anh Pháp nhờ Khởi Tâm giao khách cho Thảo" được ghi đúng người, đúng quyền.
3. Đường dự kiến: `PATCH /crm/customers/:id/status`, `/assignee`, `/categories`; `POST|DELETE /crm/customers/:id/care-team`; `POST /crm/customers/:id/enter`, `/exit`.
4. Tách `crm:gate` khỏi `crm:write`: đồng ý.
5. Không `messages:send`: ghi nhận.
6. Lệnh ghi của GoClaw vẫn phát webhook (`actor.type = "bot"`, có `apiKeyId`). GoClaw tự bỏ qua theo mục 4.3.

---

## 6. Nghiệm thu Giai đoạn 1 (bản sửa)

1. Khoá chỉ có `crm:read` + `users:read` gọi `GET /crm/customers?limit=1` → `200`, đúng hình dạng 3.3.
2. Khoá đó gọi `PATCH /contacts/:id/stage` → `403 forbidden_scope`.
3. Ant CRM đăng ký URL của GoClaw và gửi `secret` cho GoClaw qua anh Thành (secret chỉ hiện một lần). Gửi thử bằng `POST /api/v1/public-api/endpoints/:id/test`, Ant CRM sửa để chỉ gửi tới đúng endpoint đó. GoClaw xác minh chữ ký thành công. **Không dùng nút "Test Webhook" cũ ở `/settings/dev/api`.**
4. Đổi người phụ trách một khách CRM **trên màn `/crm`** → `crm.assigned` tới GoClaw trong 30 giây, có đủ `actor`, `customer`, `before`, `after`, `batch`.
5. Ant CRM gửi lại đúng lượt đã thành công ở bước 4 → cùng `X-Ant-Delivery` → GoClaw trả `200` và **không** nhắn Zalo lần hai.
6. *(thêm)* Đổi phụ trách 3 khách trong một lượt → 3 sự kiện cùng `batch.id`, `size: 3` → sale nhận **một** tin.
7. *(thêm, nếu chốt 3.4)* Trên máy thử bật chế độ "chỉ khách của mình", gọi danh sách kèm `X-Ant-Act-As` của một sale → chỉ thấy khách của sale đó.

---

## 7. Phía Ant CRM làm gì

| # | Việc |
|---|---|
| 1 | Thêm scope `crm:read`; 5 cửa đọc mục 3.2; thêm `phone` vào `GET /users`; tính `nextAppointment` từ bảng lịch hẹn |
| 2 | `X-Ant-Act-As` cho 3 cửa đọc khách (nếu chốt) |
| 3 | 5 sự kiện `crm.*`; gắn vào mọi điểm ghi liệt kê ở 4.1; dựng `actor` và `batch` |
| 4 | Gửi thử chỉ tới một endpoint; cho quản trị gửi lại lượt đã thành công |
| 5 | Test tự động, cập nhật `openapi.json` và trang `/docs` |

Không migration. Code đẩy lên `main`; anh Thành gom deploy prod. Sau deploy, Ant CRM tạo khoá và đăng ký URL.

---

## 8. Cần GoClaw trả lời để chốt

1. Đồng ý điều chỉnh 1–10 ở mục 2 (đặc biệt: tên tiếng Anh, `limit`/`offset`, khung `data`)?
2. URL HTTPS công khai để nhận webhook là gì?
3. GoClaw có gửi `X-Ant-Act-As` khi trả lời nhân sự không? (Ant CRM khuyến nghị: có.)
4. Cách gom tin theo `batch` (chờ bao lâu, câu chữ) do GoClaw quyết, chỉ cần xác nhận là sẽ gom.

Khi hai bên chốt, nội dung hợp đồng ở mục 3–4 sẽ được chép vào `ant-crm-api-request.md` để còn một bản duy nhất.
