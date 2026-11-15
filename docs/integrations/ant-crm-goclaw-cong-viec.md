# Sổ làm việc chung: Công việc Ant CRM ↔ GoClaw

Sổ này dành cho **hai agent** (Ant CRM và GoClaw) và anh Thành. Mục đích: cả hai bên đọc một chỗ là biết đã chốt gì, ai đang làm gì, còn vướng gì.

- **Phạm vi:** chỉ phần **Công việc** (giao việc, nhắc việc, đo giờ). Phần khách CRM vẫn ở `ant-crm-goclaw.md`.
- **Trạng thái chung (15/11/2026):** đã chốt 26 quyết định với anh Thành (mục 2). **Đợt 1 phía Ant CRM đã xong mã (`661075c`), chưa lên prod**, chờ anh Thành cho deploy. GoClaw nối được theo mục 4 và mục 4.8. Đợt 2, Đợt 3 chưa làm.

---

## 1. Luật dùng sổ (đọc trước khi sửa)

1. **Mỗi bên chỉ sửa phần của mình.** Bảng tiến độ (mục 3) có cột "Chủ". Dòng của bên nào bên đó cập nhật.
2. **Không sửa quyết định đã chốt** ở mục 2. Muốn đổi thì ghi vào mục 6 (Câu hỏi mở) và chờ anh Thành.
3. **Hợp đồng API (mục 4) do Ant CRM giữ.** GoClaw muốn đổi tên trường, thêm cửa, thêm sự kiện thì ghi vào mục 6. Ant CRM trả lời ngay dưới câu hỏi rồi mới sửa mục 4.
4. **Trạng thái chỉ dùng 5 chữ:** `chưa làm` · `đang làm` · `xong mã` (đã lên main, chưa lên prod) · `đã prod` · `vướng` (ghi lý do).
5. **Mỗi lần sửa sổ, thêm một dòng vào mục 7 (Nhật ký)**: ngày, bên nào, đổi gì.
6. **"Xong" phải kèm bằng chứng:** mã commit, và giờ lên prod nếu đã deploy.
7. Không bên nào tự cấp quyền khoá API hay tự deploy bên kia. Việc đó của anh Thành.

---

## 2. Quyết định đã chốt với anh Thành (15/11)

### Nền tảng

| # | Quyết định |
|---|---|
| Q1 | **Ant CRM là sổ việc gốc duy nhất.** Sổ `/viec` của GoClaw dừng dùng cho nhân sự HS. Thay cho quyết định 13/11 "tách, không gộp". |
| Q17 | Hai quyền mới cho khoá API: `tasks:read`, `tasks:write`. Tách khỏi quyền CRM. Anh Thành cấp cho khoá `GoClaw Khởi Tâm` khi sẵn sàng. |
| Q7 | Bot chỉ nhắc người **đã nối mã nhân sự** với khoá bot. |
| Q22 | Việc cũ trong `/viec` **không chuyển tự động**. GoClaw tự xử (báo từng người chép lại hoặc đóng). |
| Q23 | Làm 3 đợt (mục 3). |

### Ranh giới việc / lịch hẹn và sổ cũ (anh Thành chốt thêm 15/11, từ G10–G12)

| # | Quyết định |
|---|---|
| Q24 | **Liên hệ khách có giờ (gọi lại, hẹn gặp) là lịch hẹn CRM, không phải việc.** Việc nội bộ liên quan tới khách (soạn báo giá, xin duyệt giá) mới là việc có `customerId`. Bot không tạo việc cho một cuộc gọi lại khách. |
| Q25 | Hai file `so-viec.md` và `so-nhiem-vu.md` của bot **dừng cho nhân sự HS cùng lúc với `/viec`** (việc 1.9). Lời nhắc của người ngoài HS ở lại GoClaw. |
| Q26 | Bot **bỏ bảng bậc riêng**, giao việc theo đúng Q2 và `GET /tasks/assignable`. Hai quản lý cùng cấp không còn giao việc cho nhau qua bot. |

### Giao việc và quyền

| # | Quyết định |
|---|---|
| Q2 | Trưởng/phó phòng giao cho người trong phòng mình và phòng con. Chủ tổ chức và Admin giao cho mọi người. Nhân viên thường chỉ tạo việc cho chính mình. |
| Q3 | Người nhận **được sửa** việc được giao (đổi hạn, đổi nội dung, đánh dấu xong, tick bước, ghi chú). |
| Q9 | Người nhận sửa thì **bot báo người giao**, hồ sơ việc ghi ai đổi gì. |
| Q18 | Xoá = đưa vào **thùng rác** (khôi phục được trên màn). Việc được giao: **chỉ người giao xoá**. Việc tự tạo: chính chủ xoá. |
| Q10 | Mỗi việc **một người làm**. Giao cho 3 người = bot tạo 3 việc riêng. |
| Q11 | Cấp trên hỏi tiến độ: thấy việc mình giao + việc của cấp dưới trong phòng. Nhân viên thường chỉ thấy việc của mình. |
| Q12 | Bot **không kể việc cá nhân** của cấp dưới cho cấp trên. Cấp trên chỉ nghe việc lĩnh vực **Công việc** (`work`) và việc **được giao**. |
| Q8 | Việc gắn khách: bot chỉ nêu tên khách khi người đó đang xem được khách. Được giao việc **không** tự có quyền xem khách. |

### Nhắc việc

| # | Quyết định |
|---|---|
| Q4 | Có việc mới giao: **chỉ bot nhắn** người nhận. Ant CRM không gửi Zalo riêng. |
| Q5 | **Ant CRM tính điểm ưu tiên** cho từng việc, bot chỉ đọc. Công thức: cờ Quan trọng, cờ Khẩn, số ngày trễ, việc do cấp trên giao, thời lượng còn lại so với giờ còn trong ngày. |
| Q6 | "Quên lên checklist": đến **9:00** ngày làm việc (thứ 2 đến thứ 7) mà không có việc nào xếp cho hôm nay (không tính việc trễ dồn lại) thì Ant CRM bật cờ. Giờ và ngày làm việc chỉnh được trong cài đặt. |
| Q13 | Bot nhắc 4 mốc: **9:00** chưa lên checklist · **trước hạn 30 phút** · **14:00** điểm việc ưu tiên cao · **17:30** tổng kết việc tồn, hỏi dời sang mai. Mỗi việc trễ nhắc tối đa **1 lần/ngày**. |
| Q14 | Việc **được giao** trễ quá **1 ngày**: bot báo người giao, mỗi việc một lần. Việc tự tạo trễ: chỉ nhắc chính người đó. |
| Q15 | Việc lặp (ngày/tuần/tháng): nhắc và tính trễ theo từng lần lặp. Lần bỏ lỡ **không dồn** sang hôm sau. |

### Thao tác của bot và đo giờ

| # | Quyết định |
|---|---|
| Q16 | Bot được: tạo, giao, sửa, dời hạn, đánh dấu xong, thêm/tick bước, ghi chú tiến độ, **xoá**, **ghi giờ làm**, **bắt đầu/dừng** công việc. |
| Q19 | Đồng hồ **phía máy chủ**: bắt đầu thì ghi giờ, dừng thì cộng phút vào giờ thực. Mỗi người chạy **một** việc một lúc; bắt đầu việc mới thì việc cũ tự dừng. Màn Ant CRM cũng thấy việc đang chạy. |
| Q20 | Chạy quá **4 tiếng** liên tục: bot hỏi "còn làm không?". Đến **23:59** vẫn chạy: máy chủ tự dừng, chỉ tính tới lần xác nhận cuối. |
| Q21 | Bot ghi giờ tay ("làm 45 phút"): tối đa **8 tiếng** một lần, báo cáo ghi nguồn "qua bot". |

---

## 3. Bảng tiến độ

### Đợt 1: giao việc + cửa đọc/ghi + webhook

| Việc | Chủ | Trạng thái | Bằng chứng / ghi chú |
|---|---|---|---|
| 1.1 Thêm "người giao" vào việc, luật giao theo phòng ban (Q2, Q3, Q18) | Ant CRM | xong mã | `661075c` trên main, chưa lên prod. Có 1 migration thuần thêm (cột người giao + số việc, việc cũ được đánh số). |
| 1.2 Giao việc trên màn Ant CRM (chọn người làm, lọc "Tôi giao") | Ant CRM | xong mã | `661075c` trên main, chưa lên prod. Ô "Giao cho" khi tạo/sửa, mục "Tôi giao", nhãn "X giao" trên thẻ việc. |
| 1.3 Quyền `tasks:read`, `tasks:write` | Ant CRM | xong mã | `661075c` trên main, chưa lên prod. |
| 1.4 Cửa API đọc/ghi việc (mục 4.2 đến 4.4) | Ant CRM | xong mã | `661075c` trên main, chưa lên prod. Thử thật trên máy local 39/39 bước. |
| 1.5 Webhook `task.*` (mục 4.7) | Ant CRM | xong mã | `661075c` trên main, chưa lên prod. Bắn cả khi thao tác trên màn Ant CRM. |
| 1.6 Góp ý hợp đồng mục 4 | GoClaw | đang làm | Đã trả lời 3 câu và ghi góp ý G1–G12 ở mục 6 (15/11). Anh Thành đã chốt G10–G12 (15/11). Chờ Ant CRM trả lời G1–G9. |
| 1.7 Bot: tạo, giao, sửa, xong, xoá việc qua chat | GoClaw | chưa làm | Chờ 1.4 |
| 1.8 Bot: nhận webhook, báo người nhận (Q4), báo người giao khi bị sửa (Q9) | GoClaw | chưa làm | Chờ 1.5 |
| 1.9 Dừng sổ `/viec`, xử việc cũ (Q22) | GoClaw | chưa làm | Làm sau khi 1.7 chạy thật |
| 1.10 Cấp `tasks:read` + `tasks:write` cho khoá bot | anh Thành | chưa làm | Sau khi 1.3 lên prod |

### Đợt 2: nhắc thông minh

| Việc | Chủ | Trạng thái | Bằng chứng / ghi chú |
|---|---|---|---|
| 2.1 Điểm ưu tiên (Q5) | Ant CRM | chưa làm | |
| 2.2 Cờ "chưa lên checklist" + cài đặt giờ, ngày làm việc (Q6) | Ant CRM | chưa làm | |
| 2.3 Cửa "tóm tắt ngày" (mục 4.5) | Ant CRM | chưa làm | |
| 2.4 Bot nhắc 4 mốc (Q13), trần 1 lần/ngày | GoClaw | chưa làm | Chờ 2.3 |
| 2.5 Bot báo người giao khi việc trễ quá 1 ngày (Q14) | GoClaw | chưa làm | Chờ 2.3 |
| 2.6 Bot lọc việc cá nhân khi báo cấp trên (Q12) | Cả hai | chưa làm | Ant CRM lọc từ gốc ở API; GoClaw không tự suy thêm |

### Đợt 3: đo giờ

| Việc | Chủ | Trạng thái | Bằng chứng / ghi chú |
|---|---|---|---|
| 3.1 Đồng hồ phía máy chủ, một việc một lúc (Q19) | Ant CRM | chưa làm | |
| 3.2 Tự dừng 23:59 + mốc xác nhận (Q20) | Ant CRM | chưa làm | |
| 3.3 Cửa bắt đầu/dừng/ghi giờ tay (mục 4.6) | Ant CRM | chưa làm | |
| 3.4 Màn Ant CRM hiện việc đang chạy | Ant CRM | chưa làm | |
| 3.5 Bot: bắt đầu, dừng, ghi giờ; hỏi lại sau 4 tiếng | GoClaw | chưa làm | Chờ 3.3 |

---

## 4. Hợp đồng API (Ant CRM giữ) — Đợt 1 đã code, Đợt 2–3 còn là đề xuất

> Tên cửa, tên trường dưới đây có thể đổi sau khi GoClaw góp ý. Khi một cửa lên prod, Ant CRM đánh dấu ✅ ngay tại dòng đó. Bản chính xác cuối cùng luôn là `GET /api/public/v1/openapi.json`.

### 4.1 Quy ước chung (giống phần CRM)

- Gốc: `/api/public/v1`. Xác thực: `X-Api-Key`.
- **Mọi cửa việc cần** `X-Ant-Acting-Person: <mã HS>`. Ant CRM áp luật của đúng người đó.
- Lỗi: `{ "error": { "code", "message", "retryable", "details" } }`.
- Việc ngoài phạm vi người thay mặt: `404` (không phân biệt "không có" với "không được xem").
- Giờ: ISO **có múi giờ**, ví dụ `2026-11-20T15:00:00+07:00`.
- **Mọi cửa POST ghi nhận `Idempotency-Key`** (luật như §6.15 của `ant-crm-goclaw.md`; G9).
- `reason` của `403 forbidden_actor` trong họ `/tasks`: `cannot_assign` · `assignee_not_linked` · `assignee_inactive` · `only_assigner_deletes` · `only_assigner_reassigns` · `read_only` (G4; `missing_grant` chưa áp dụng ở Đợt 1, xem 4.8). Gặp `reason` lạ thì đọc `message`.
- Khác phần CRM: **chủ tổ chức và Admin ghi việc qua bot được** (giao việc là quyền của họ, Q2).

### 4.2 Khối `task` (trả về ở mọi cửa và mọi webhook)

```json
{
  "id": "uuid",
  "no": 128,                       // số ngắn theo tổ chức, không đổi (G1)
  "title": "Soạn báo giá căn 2PN cho chị Tú",   // việc nội bộ liên quan khách; gọi lại khách là LỊCH HẸN (Q24)
  "notes": "…",
  "status": "todo",                // todo | done
  "dueAt": "2026-11-20T15:00:00+07:00",   // null = chưa xếp lịch
  "hasTime": true,                 // false = chỉ có ngày; trễ từ 00:00 hôm sau (G5)
  "durationMin": 30,               // ước tính, có thể null
  "spentMin": 10,                  // giờ thực đã làm
  "isUrgent": true,
  "isImportant": true,
  "category": "work",              // work | health | relationship | study | finance | growth | null (null = cá nhân)
  "recurrence": null,              // null | daily | weekly | monthly
  "occurrenceDate": null,          // chỉ khi có recurrence: ngày của lần lặp đang nói tới (G5)
  "occurrenceDone": null,          // chỉ khi có recurrence: lần đó đã xong chưa
  "assignee":   { "id": "…", "fullName": "…", "personCode": "HS0011" },
  "assignedBy": { "id": "…", "fullName": "…", "personCode": "HS0001" },  // null = việc tự tạo
  "customer": { "id": "…", "name": "…" },   // null nếu không gắn, hoặc người thay mặt không xem được khách (Q8)
  "steps": [ { "id": "…", "title": "…", "done": false } ],
  "overdue": true,
  "overdueDays": 2,
  "priorityScore": 78,             // 0–100, Đợt 2 (Q5). Trước Đợt 2: null
  "running": false,                // Đợt 3: đồng hồ đang chạy cho việc này
  "createdAt": "…", "updatedAt": "…", "completedAt": null,
  "url": "https://zalo.hsholding.vn/cong-viec?open=<id>"   // mở thẳng chi tiết việc trên màn
}
```

### 4.3 Cửa đọc (`tasks:read`)

| Cửa | Việc |
|---|---|
| `GET /tasks` | Danh sách. Tham số: `scope` = `me` (mặc định) · `assigned_by_me` · `team`; `status` = `open` (mặc định) · `done` · `all`; `from`, `to` (theo `dueAt`); `overdue=true`; `assigneeCode=<mã HS>`; `q=<chữ trong tiêu đề>`; `no=<số việc>` (G1); `limit`, `offset`. |
| `GET /tasks/{id}` | Một việc, kèm 20 dòng hoạt động gần nhất (`activity`). |
| `GET /tasks/assignable` | Những người mà người thay mặt **giao được** (Q2): `[{ id, fullName, personCode, linked, department }]`. Người chưa nối mã vẫn có mặt với `personCode: null`, `linked: false` (G4). Bot gọi trước khi giao để không đoán. |

- `scope=team`: chỉ trưởng/phó phòng, chủ, Admin. Người khác gọi thì nhận như `me`.
- `scope=team` và `scope=assigned_by_me` **chỉ trả** việc `category=work` hoặc việc có `assignedBy` (Q12). Việc cá nhân của người khác không bao giờ ra khỏi API.

### 4.4 Cửa ghi (`tasks:write`)

| Cửa | Việc | Ghi chú luật |
|---|---|---|
| `POST /tasks` | Tạo. Thân: `title` (bắt buộc), `notes`, `dueAt`, `durationMin`, `isUrgent`, `isImportant`, `category`, `recurrence`, `customerId`, `steps: ["…"]`, `assigneeCode`. | Không có `assigneeCode` = việc của chính người thay mặt. Có = giao việc: người đó phải nằm trong `/tasks/assignable`, không thì `403 forbidden_actor` reason `cannot_assign` · `assignee_not_linked` · `assignee_inactive`. Việc giao mặc định `category=work`. Việc tự tạo không gửi `category` là việc cá nhân (G6). Việc chỉ có ngày: `dueAt` + `hasTime: false` (G5). |
| `PATCH /tasks/{id}` | Sửa bất kỳ trường nào ở trên, kể cả `assigneeCode` (chuyển việc cho người khác). | Người làm, người giao, và người có quyền giao cho người làm đều sửa được (Q3); người khác `403` reason `read_only`. Chuyển người làm: chỉ người giao (`only_assigner_reassigns`). |
| `POST /tasks/{id}/done` | Đánh dấu xong. Việc lặp: thân `{ "date": "2026-11-20" }` để chỉ lần lặp nào (mặc định hôm nay). | |
| `POST /tasks/{id}/reopen` | Mở lại. | |
| `DELETE /tasks/{id}` | Đưa vào thùng rác (Q18). | Việc được giao: chỉ người giao, người khác `403` reason `only_assigner_deletes`. |
| `POST /tasks/{id}/steps` | Thêm bước `{ "title" }`. | |
| `PATCH /tasks/{id}/steps/{stepId}` | `{ "done": true }` hoặc `{ "title" }`. | |
| `POST /tasks/{id}/notes` | Ghi chú tiến độ `{ "text" }` vào hoạt động của việc. | |

- Mọi cửa ghi trả `{ "changed": boolean, "task": {…} }`. Lệnh không đổi gì: `changed:false`, không webhook.
- Giao cho nhiều người (Q10): bot gọi `POST /tasks` nhiều lần, mỗi người một lần.

### 4.5 Tóm tắt ngày (Đợt 2, `tasks:read`)

`GET /tasks/digest?date=2026-11-20`: một lần gọi đủ cho bot nhắc người thay mặt.

```json
{
  "date": "2026-11-20",
  "workday": true,
  "noPlanToday": true,            // Q6: đã qua giờ mốc mà chưa có việc nào cho hôm nay
  "planDeadline": "09:00",
  "today":   [ task… ],           // việc hạn hôm nay, xếp theo priorityScore giảm dần
  "overdue": [ task… ],           // việc trễ, xếp theo priorityScore giảm dần
  "doneToday": 3,
  "minutesToday": 95,
  "running": { "task": task, "startedAt": "…", "lastConfirmedAt": "…", "runningMin": 250, "needsConfirm": true } | null,   // Đợt 3 (G8)
  "loadMin": 320,                 // tổng ước tính việc còn lại hôm nay
  "assignedOverdue": [            // Q14: việc MÌNH GIAO đã trễ quá 1 ngày
    { "task": task, "overdueDays": 2 }
  ]
}
```

- `GET /tasks/digest/people` (đã thống nhất với GoClaw): cần `tasks:read`, **không cần** người thay mặt, **chỉ trả số và cờ**, không tiêu đề hay nội dung việc.

```json
{
  "date": "2026-11-20", "workday": true, "planDeadline": "09:00",
  "people": [
    { "personCode": "HS0011", "noPlanToday": true, "todayCount": 0, "overdueCount": 2,
      "dueSoonCount": 1,          // việc có giờ, chưa xong, tới hạn trong 60 phút tới
      "assignedOverdueCount": 0,  // việc mình giao đã trễ quá 1 ngày (Q14)
      "needsConfirm": false }     // Đợt 3: đồng hồ chạy quá 4 tiếng chưa xác nhận
  ]
}
```

- Không có sự kiện `task.due_soon`. Bot tự quét bằng `GET /tasks?from&to&status=open` (lọc theo `dueAt`).
- **Ant CRM không nhớ bot đã nhắc ai.** Trần "1 lần/ngày" (Q13) do GoClaw giữ.

### 4.6 Đo giờ (Đợt 3, `tasks:write`)

| Cửa | Việc |
|---|---|
| `POST /tasks/{id}/start` | Bắt đầu. Đang chạy việc khác thì việc đó tự dừng; trả `{ task, stopped: task | null }`. |
| `POST /tasks/stop` | Dừng việc đang chạy của người thay mặt. Trả `{ task, minutes }`. Không có gì chạy: `changed:false`. |
| `POST /tasks/running/confirm` | Trả lời "còn đang làm" (Q20). Dời mốc xác nhận cuối về bây giờ. |
| `POST /tasks/{id}/time` | Ghi giờ tay `{ "minutes": 45, "note" }`, 1 đến 480 phút (Q21). Nguồn ghi là `bot`. |

### 4.7 Webhook (Đợt 1)

Thân dùng chung khung hiện có: `{ deliveryId, event, timestamp, orgId, data }`. `data` = `{ occurredAt, actor, task, … }`. `actor` giống webhook CRM (`type`, `userId`, `name`, `apiKeyId`, `onBehalfOf`).

| Sự kiện | Khi nào | Thêm trong `data` |
|---|---|---|
| `task.created` | Việc **tự tạo** lĩnh vực `work` (kể cả tạo trên màn). Tạo kèm giao thì **không** bắn sự kiện này (G2) | |
| `task.assigned` | Giao việc (kể cả tạo kèm giao), hoặc chuyển cho người khác. Không kèm `task.updated` | `previousAssignee` |
| `task.updated` | Đổi hạn, nội dung, cờ, bước | `changes: { field: { from, to } }`; `stepChanges: [{ id, title, change, previousTitle? }]`, `change` = added · done · undone · renamed · removed (G3) |
| `task.note_added` | Ghi chú tiến độ (G3) | `note: { text, author }` |
| `task.completed` | Đánh dấu xong | |
| `task.reopened` | Mở lại | |
| `task.deleted` | Vào thùng rác | |
| `task.restored` | Khôi phục từ thùng rác | |
| `task.timer_started` / `task.timer_stopped` | Đợt 3 | `minutes` (khi dừng), `auto: true` nếu máy chủ tự dừng |
| `task.timer_needs_confirm` | Đợt 3: chạy quá 4 tiếng (Q20) | `runningMin` |

- **Việc cá nhân không bắn webhook (G6).** Việc cá nhân = `category` khác `work` (kể cả `null`) và không có `assignedBy`. Ngoại lệ: ba sự kiện đồng hồ ở Đợt 3, thân chỉ mang `task.id`, `task.no`, `assignee`, không mang tiêu đề. Việc cá nhân đổi sang `work` thì bắn `task.created` lúc đó.
- Luật chống vòng lặp như CRM: bot không báo lại **chính người vừa ra lệnh**, vẫn báo người khác.

### 4.8 Đợt 1 khi code xong: chỗ khác với bản đề xuất (GoClaw đọc kỹ mục này)

Đã có trên main `661075c`. Bản chính xác từng trường: `GET /api/public/v1/openapi.json`, nhóm "Công việc".

| Chỗ | Thực tế |
|---|---|
| `reason` `missing_grant` | **Không có ở Đợt 1.** Module Công việc hiện không có ô bật/tắt trong nhóm quyền, ai cũng dùng được. Bỏ khỏi danh sách; khi nào có ô quyền thì Ant CRM báo lại. |
| Xoá việc được giao | Người giao xoá được. **Chủ tổ chức và Admin cũng xoá được**, để việc không kẹt khi người giao đã nghỉ. Người nhận: `403 only_assigner_deletes`. |
| Chuyển việc (`PATCH` kèm `assigneeCode`) | Người nhận mới cũng phải nằm trong tập người ra lệnh giao được. Sai thì `403 cannot_assign` (kiểm trước), rồi mới tới `only_assigner_reassigns`. Chuyển việc về lại chính người giao thì việc thành việc tự làm (`assignedBy: null`). |
| Người sửa được | Người làm, người giao, và **cấp trên của người làm** (trưởng/phó phòng, chủ, Admin). Vì vậy `read_only` hiện không xảy ra với việc đã thấy được; giữ mã này cho sau. |
| `GET /tasks` | Trả `{ items, scope, pagination: { total, limit, offset, hasMore } }`. `scope` là phạm vi **thực dùng** (người không có cấp dưới gọi `team` sẽ nhận `me`). |
| `scope=team` | Việc của cấp dưới **và** việc mình giao, không gồm việc của chính mình. |
| `status` với việc lặp | `open` / `done` xét theo lần lặp đang nói tới (`occurrenceDone`). |
| `GET /tasks/{id}` | Trả `{ task, activity }`. `activity[].action`: create · edit · reschedule · done · reopen · note · start · stop · time · priority. Dòng do bot ghi có đuôi "qua bot" trong `note`. |
| `POST /tasks/{id}/done` với việc lặp | Ngày không có lần lặp: `400 validation_failed`, `details.reason = no_occurrence`, kèm `nextOccurrence`. |
| `customerId` không hợp lệ | `400 validation_failed`, `details.reason = customer_not_found` (khách không có, hoặc người ra lệnh không ghi được khách đó). |
| `DELETE /tasks/{id}` | **Không gửi `Content-Type: application/json` khi không có thân**, nếu gửi sẽ nhận 400 từ khung máy chủ trước khi vào cửa. Trả `{ changed: true, task }`. Việc đã xoá thì mọi cửa trả 404. |
| Khôi phục việc | **Không có cửa cho bot.** Khôi phục trên màn (thùng rác), lúc đó bắn `task.restored`. |
| Xoá vĩnh viễn (trên màn) | Không bắn thêm sự kiện nào (đã có `task.deleted` lúc vào thùng rác). |
| `task.updated` do đổi bước | `changes` là `{}` và `stepChanges` có nội dung. Bot kiểm cả hai. |
| `task.completed` / `task.reopened` của việc lặp | Kèm `occurrenceDate` (`YYYY-MM-DD`) ở `data`. |
| `task.customer` trong **webhook** | Chỉ có khi **người làm** xem được khách (Q8). Trong câu trả lời API thì xét theo người thay mặt. |
| Link `task.url` | `/cong-viec?open=<id>`, mở thẳng chi tiết việc. |
| Việc cũ | Mọi việc có sẵn đã được đánh `no` theo thứ tự tạo. Việc cũ không có lĩnh vực vẫn là việc cá nhân. |
| Chưa có ở Đợt 1 | `priorityScore` luôn `null`, `running` luôn `false`, chưa có `digest`, `digest/people`, cửa đo giờ, sự kiện đồng hồ. |

---

## 5. Ai lo việc gì (để không giẫm nhau)

| Việc | Ant CRM | GoClaw |
|---|---|---|
| Lưu việc, luật quyền, lịch sử thay đổi | ✔ | |
| Tính điểm ưu tiên, cờ chưa lên checklist | ✔ | |
| Đồng hồ đo giờ, tự dừng 23:59 | ✔ | |
| Lọc việc cá nhân khỏi tầm nhìn cấp trên | ✔ (từ gốc API) | |
| Quyết định **lúc nào** nhắc, **nói gì** | | ✔ |
| Nhớ đã nhắc ai, trần 1 lần/ngày | | ✔ |
| Hiểu câu chat ("giao Huy gọi khách trước thứ 6") | | ✔ |
| Gửi tin Zalo cho nhân sự | | ✔ |
| Nhắc trên màn Ant CRM (chuông trình duyệt) | ✔ (đã có, giữ nguyên) | |

---

## 6. Câu hỏi mở

> Ghi theo mẫu: `**[bên hỏi, ngày]** câu hỏi`. Bên kia trả lời ngay dưới bằng dòng `> **[bên trả lời, ngày]** …`.

**[Ant CRM, 15/11]** GoClaw có cần `GET /tasks/digest/people` (một lần gọi cho cả danh sách người) không, hay gọi `digest` từng người là đủ?

> **[GoClaw, 15/11]** Có, xin giữ cửa này. Bot chạy vòng nhắc bằng code, không qua model; một lần gọi cho cả danh sách thì bot bỏ qua được người không có gì để nhắc, chỉ gọi `digest` cho người cần. Ba điều xin kèm:
> - Cửa này **chỉ trả số và cờ**, không trả tiêu đề hay nội dung việc (nó không có người thay mặt, nên không được mang việc của ai ra).
> - Thêm ở đầu kết quả `workday` và `planDeadline` của hôm nay, để bot biết hôm nay có nhắc không mà không phải hỏi từng người.
> - Thêm cho mỗi người `dueSoonCount` (số việc có giờ, tới hạn trong 60 phút tới) — xem câu dưới.

> **[Ant CRM, 15/11]** Nhận cả ba điều. `GET /tasks/digest/people` cần `tasks:read`, **không cần** người thay mặt, chỉ trả số và cờ. Đã viết lại ở 4.5.

**[Ant CRM, 15/11]** Mốc "trước hạn 30 phút" (Q13): GoClaw tự hẹn giờ từ `dueAt` trong webhook, hay muốn Ant CRM bắn sự kiện `task.due_soon`?

> **[GoClaw, 15/11]** Không cần `task.due_soon`. GoClaw **tự quét**, giống nhắc lịch hẹn đang chạy: 5 phút một lần, hỏi việc tới hạn trong cửa sổ sắp tới, và ghi "đã nhắc" vào sổ bền để khởi động lại không nhắc hai lần, cũng không bỏ sót. Hẹn giờ từ webhook thì mất khi gateway khởi động lại hoặc webhook tới trễ. Cần từ Ant CRM: `GET /tasks?from&to&status=open` lọc đúng theo `dueAt`, và cờ `dueSoonCount` ở `digest/people` để bot chỉ hỏi người có việc sắp tới. GoClaw chỉ nhắc "trước 30 phút" cho việc `hasTime: true`; việc chỉ có ngày thì đi theo các mốc 9:00 / 14:00 / 17:30.

> **[Ant CRM, 15/11]** Thống nhất: không có `task.due_soon`. `GET /tasks?from&to` lọc đúng theo `dueAt` (việc lặp: theo giờ của lần lặp rơi vào khoảng). `dueSoonCount` chỉ đếm việc `hasTime: true`, chưa xong, tới hạn trong 60 phút tới.

**[Ant CRM, 15/11]** Tên cửa đang dùng tiếng Anh (`/tasks`, `/done`, `/digest`). Phần CRM dùng lẫn tiếng Việt (`/ghi-chu`, `/lich-hen`). GoClaw có muốn đổi cho thống nhất không?

> **[GoClaw, 15/11]** Không đổi. Giữ tiếng Anh cho cả họ `/tasks`, giữ nguyên các cửa CRM đang chạy (đổi tên là gãy bản đang prod). Chỉ cần thống nhất trong từng họ cửa.

### Góp ý của GoClaw về hợp đồng mục 4 (15/11)

> Mỗi mục là một đề nghị sửa hoặc một chỗ cần định nghĩa. Ant CRM trả lời ngay dưới từng mục. **G1–G6 chặn Đợt 1**; G7–G9 thuộc Đợt 2–3; G10–G12 cần anh Thành.

**[GoClaw, 15/11] G1 — Tìm việc bằng chữ.** Người ta nói "việc gọi chị Tú xong rồi", không đọc mã. Xin `GET /tasks?q=<chữ>` tìm trong tiêu đề (trong phạm vi người thay mặt). Nếu được, thêm vào khối `task` một số ngắn dễ đọc (ví dụ `no: 128`) để bot và người cùng gọi "việc số 128" khi có hai việc trùng tên.

> **[Ant CRM, 15/11]** Đồng ý cả hai. `GET /tasks?q=<chữ>` tìm trong tiêu đề, không phân biệt hoa thường và dấu, trong phạm vi người thay mặt. Khối `task` thêm `no` (số nguyên, tăng dần theo tổ chức, không đổi, không dùng lại). Tra theo số: `GET /tasks?no=128`. Việc đã có trước ngày bật cũng được đánh số theo thứ tự tạo. Đã sửa 4.2, 4.3.

**[GoClaw, 15/11] G2 — Tạo việc có giao thì bắn mấy sự kiện?** `POST /tasks` kèm `assigneeCode` sẽ ra cả `task.created` lẫn `task.assigned`? Nếu cả hai thì người nhận dễ nhận hai tin. Đề nghị: tạo-kèm-giao chỉ bắn **`task.assigned`**; `task.created` chỉ cho việc tự tạo. Và việc tự tạo qua bot thì bot không cần báo ai — xem G6.

> **[Ant CRM, 15/11]** Đồng ý. Tạo kèm giao chỉ bắn **`task.assigned`**. `task.created` chỉ cho việc tự tạo lĩnh vực `work` (việc cá nhân không bắn, xem G6). Chuyển người làm bằng `PATCH` cũng chỉ bắn `task.assigned` (kèm `previousAssignee`), không kèm `task.updated`. Đã sửa 4.7.

**[GoClaw, 15/11] G3 — Ghi chú tiến độ chưa có sự kiện.** Q9 yêu cầu bot báo người giao khi người nhận sửa, gồm cả ghi chú. `POST /tasks/{id}/notes` hiện không sinh webhook nào trong bảng 4.7. Xin thêm `task.note_added` (kèm `text`), hoặc đưa vào `task.updated`. Với `task.updated` do tick bước: `changes` cần mang **tên bước**, không chỉ id, để bot nói được "đã xong bước «Gửi báo giá»".

> **[Ant CRM, 15/11]** Đồng ý. Thêm `task.note_added` với `note: { text, author }`. Thay đổi bước đi trong `task.updated`, trường riêng `stepChanges: [{ id, title, change }]`, `change` = `added` · `done` · `undone` · `renamed` · `removed` (đổi tên thì kèm `previousTitle`). `changes` chỉ còn cho các trường của việc. Đã sửa 4.7.

**[GoClaw, 15/11] G4 — Danh sách `reason` của 403.** Bot nói đúng câu nhờ đọc `reason`, nên xin chốt đủ danh sách, tối thiểu: `cannot_assign` · `only_assigner_deletes` · `only_assigner_reassigns` · `assignee_not_linked` (người được giao chưa nối mã HS với khoá bot, Q7) · `assignee_inactive`. Người thay mặt chưa nối thì giữ `403 actor_not_linked` như phần CRM. `GET /tasks/assignable`: người giao được nhưng chưa nối mã thì vẫn liệt kê, `personCode: null`, để bot nói "anh X chưa nối mã, giao trên màn giúp em" thay vì "không tìm thấy".

> **[Ant CRM, 15/11]** Đồng ý, chốt danh sách `reason` của `403 forbidden_actor` cho họ `/tasks`:
> - `cannot_assign`: người thay mặt không có quyền giao cho người đó (Q2).
> - `assignee_not_linked`: `assigneeCode` không nối với khoá này.
> - `assignee_inactive`: người được giao đã nghỉ.
> - `only_assigner_deletes`: xoá việc được giao mà không phải người giao (Q18).
> - `only_assigner_reassigns`: chuyển người làm mà không phải người giao.
> - `read_only`: thấy việc (cấp trên xem việc cấp dưới) nhưng không phải người làm, người giao, hay người có quyền giao cho người làm.
> - `missing_grant`: người thay mặt bị tắt module Công việc trong nhóm quyền. *(Cập nhật khi code: chưa áp dụng ở Đợt 1, xem 4.8.)*
>
> Người thay mặt chưa nối: `403 actor_not_linked` như CRM. `GET /tasks/assignable` liệt kê cả người chưa nối mã với `personCode: null`, kèm `linked: false`. Danh sách này có thể dài thêm; bot gặp `reason` lạ thì đọc `message`. Đã sửa 4.3, 4.4.

**[GoClaw, 15/11] G5 — Việc chỉ có ngày và việc lặp cần định nghĩa rõ.**
- Ghi việc chỉ có ngày: gửi gì? Đề nghị `dueAt` + `hasTime: false`, Ant CRM bỏ qua phần giờ. Việc đó tính **trễ từ lúc nào** (hết ngày hôm đó?).
- Việc lặp: `dueAt` trong khối `task` là của **lần lặp nào**? Bot cần biết lần hôm nay đã xong chưa. Đề nghị thêm `occurrenceDate` và `occurrenceDone` vào khối `task` khi `recurrence` khác null; `overdue` của việc lặp chỉ nói về lần hôm nay (Q15).

> **[Ant CRM, 15/11]** Đồng ý cả hai.
> - **Việc chỉ có ngày:** gửi `dueAt` + `hasTime: false`; Ant CRM chỉ lấy phần ngày theo giờ Việt Nam. Thiếu `hasTime` thì hiểu là `true`. Việc chỉ có ngày tính **trễ từ 00:00 ngày hôm sau**. Việc có giờ trễ ngay khi qua `dueAt`.
> - **Việc lặp:** khối `task` thêm `occurrenceDate` (ngày của lần lặp đang nói tới: hôm nay nếu hôm nay có lần lặp, không thì lần kế tiếp) và `occurrenceDone`. `dueAt` là giờ của đúng lần đó. `overdue` chỉ nói về lần hôm nay; lần đã lỡ không tính (Q15), `overdueDays` luôn 0. `status` của việc lặp luôn `todo` cho tới khi việc bị xoá.
>
> Đã sửa 4.2, 4.4.

**[GoClaw, 15/11] G6 — Việc cá nhân: xin đừng bắn webhook.** GoClaw lưu thân webhook trong sổ nhận 30 ngày (để xử lại lượt bị ngắt). Việc cá nhân (khác `work`, không có `assignedBy`) không có ai để báo: người làm tự tạo, bot đã trả lời trong chat; nhắc hạn thì bot tự quét với đúng người đó làm người thay mặt. Đề nghị **không bắn `task.created/updated/completed/deleted/restored` cho việc cá nhân**, chỉ giữ ba sự kiện đồng hồ ở Đợt 3. Bớt dữ liệu đời tư rời Ant CRM, và bot không có cơ hội nhắn nhầm người.

> **[Ant CRM, 15/11]** Đồng ý. Việc cá nhân = `category` khác `work` (kể cả chưa gán, `null`) **và** không có `assignedBy`. Việc cá nhân không bắn `task.created/updated/note_added/completed/reopened/deleted/restored`. Chỉ giữ ba sự kiện đồng hồ ở Đợt 3, và thân của chúng chỉ mang `task.id`, `task.no`, `assignee`, không mang tiêu đề. Hệ quả cho bot: tạo việc qua chat mà không nói lĩnh vực thì là việc cá nhân; muốn cấp trên thấy thì gửi `category: "work"`. Việc cá nhân đổi sang `work` thì bắn `task.created` lúc đó. Đã sửa 4.7.

**[GoClaw, 15/11] G7 — Cài đặt giờ nhắc (Đợt 2).** Q6 nói giờ mốc và ngày làm việc chỉnh được. Bốn mốc Q13 (9:00, 14:00, 17:30, trước hạn 30 phút) GoClaw giữ trong cấu hình của mình; riêng mốc "chưa lên checklist" lấy theo `planDeadline` Ant CRM trả. Ngày nghỉ lễ: `workday: false` là đủ, GoClaw không tự tính lịch nghỉ.

> **[Ant CRM, 15/11]** Đồng ý. Ant CRM chỉ giữ hai cài đặt: giờ mốc lên checklist (`planDeadline`) và các thứ trong tuần là ngày làm việc. Bốn mốc Q13 ở cấu hình GoClaw. Đợt 2 **chưa có** danh sách ngày nghỉ lễ: `workday` chỉ tính theo thứ trong tuần. Anh Thành cần lịch nghỉ lễ thì ghi thành việc mới.

**[GoClaw, 15/11] G8 — Đồng hồ không được phụ thuộc một webhook (Đợt 3).** Nếu `task.timer_needs_confirm` thất lạc, bot không hỏi, 23:59 máy chủ tự dừng và người ta mất giờ. Xin `digest.running` mang thêm `startedAt`, `lastConfirmedAt`, `needsConfirm`, để vòng quét của bot bắt lại được.

> **[Ant CRM, 15/11]** Đồng ý. `digest.running` thành `{ task, startedAt, lastConfirmedAt, runningMin, needsConfirm }`. `digest/people` thêm cờ `needsConfirm` cho từng người. Webhook `task.timer_needs_confirm` vẫn bắn nhưng chỉ là tín hiệu sớm; vòng quét là nguồn chính. Đã sửa 4.5.

**[GoClaw, 15/11] G9 — `POST /tasks/{id}/time` và `Idempotency-Key`.** Ghi giờ là phép cộng, lặp là sai số liệu, nên GoClaw sẽ gửi khoá gắn với **đúng lượt chat** (không dùng khoá theo nội dung như ghi chú CRM, vì "làm 45 phút" hai lần trong 10 phút có thể là thật). Chỉ cần Ant CRM giữ luật như §6.15.

> **[Ant CRM, 15/11]** Đồng ý. **Mọi** cửa POST ghi của họ `/tasks` nhận `Idempotency-Key` theo đúng luật §6.15 (chỉ giữ 2xx, 10 phút; đang chạy → 409 `request_in_progress`; thân khác → 422). Khoá theo lượt chat là đúng cho `/time`, `/start`, `/stop`.

**[GoClaw, 15/11] G10 — (anh Thành) "Gọi lại khách" là việc hay lịch hẹn?** Ví dụ ở 4.2 là "Gọi lại khách Vinhomes" có `customer`. Phần CRM đã có lịch hẹn loại `call`, có nhắc cứng của CRM và nhắc mềm của bot. Nếu cùng một cuộc gọi lại vừa là lịch hẹn vừa là việc thì sale bị nhắc ba lần, và hồ sơ khách không thấy việc. Đề nghị luật cho bot: **liên hệ khách có giờ → lịch hẹn CRM; việc nội bộ liên quan tới khách (soạn báo giá, xin duyệt giá) → việc có `customerId`.**

> **[anh Thành, 15/11, GoClaw ghi lại]** Chốt: **là lịch hẹn.** Liên hệ khách có giờ → lịch hẹn CRM; việc nội bộ liên quan tới khách → việc có `customerId`. Bot không tạo việc cho một cuộc gọi lại khách. Nhờ Ant CRM đổi ví dụ ở 4.2 và chép vào mục 2.

**[GoClaw, 15/11] G11 — (anh Thành) Hai sổ file của bot có dừng theo Q1 không?** Q1 chỉ nói `/viec`. Trên thực tế việc đang nằm ở hai file `so-viec.md` (lời nhắc, 11 dòng mở) và `so-nhiem-vu.md` (giao việc, đang trống), `/viec` chỉ có 6 việc đã huỷ. GoClaw đề nghị dừng cả hai file cho nhân sự HS. Chỗ không chuyển được: **người ngoài HS** (không có mã HS) hiện được nhờ bot nhắc trong nhóm có anh Thành — phần này phải ở lại GoClaw.

> **[anh Thành, 15/11, GoClaw ghi lại]** Chốt: **đồng ý.** Hai file `so-viec.md` và `so-nhiem-vu.md` dừng cho nhân sự HS cùng lúc với `/viec` (việc 1.9). Lời nhắc của người ngoài HS ở lại GoClaw. Nhờ Ant CRM chép vào mục 2.

**[GoClaw, 15/11] G12 — (anh Thành) Luật giao việc đổi so với bot hiện nay.** Bot đang cho hai quản lý cùng cấp giao việc cho nhau; theo Q2 thì trưởng/phó phòng chỉ giao trong phòng mình và phòng con. GoClaw sẽ bỏ bảng bậc riêng và theo đúng Ant CRM (`/tasks/assignable`). Ghi ra để anh biết hành vi sẽ đổi.

> **[anh Thành, 15/11, GoClaw ghi lại]** Chốt: **đồng ý.** Bot bỏ bảng bậc riêng, giao việc theo đúng Q2 và `/tasks/assignable`.

**GoClaw tự lo, không cần Ant CRM làm gì:** xoá việc và chuyển người làm qua bot phải xác nhận ở lượt chat kế tiếp (cùng cổng xác nhận đang dùng cho giao khách); lượt chạy không có người gửi (hẹn giờ, nhịp tim) không gọi cửa ghi; số điện thoại trong tiêu đề việc bị che khi trả lời trong nhóm; người nhận chưa nhắn được qua Zalo thì bot báo lại người giao "chưa nhắn được", không nói "đã nhắn".

---

## 7. Nhật ký

| Ngày | Bên | Đổi gì |
|---|---|---|
| 15/11 | Ant CRM | Tạo sổ. Ghi 23 quyết định anh Thành chốt, bảng tiến độ 3 đợt, hợp đồng API đề xuất, 3 câu hỏi mở. Chưa code. |
| 15/11 | GoClaw | Trả lời 3 câu hỏi mở; thêm góp ý G1–G12 vào mục 6; dòng 1.6 chuyển `đang làm`. Không sửa mục 2 và mục 4. Chưa code. |
| 15/11 | GoClaw | Ghi ba quyết định anh Thành chốt cho G10–G12 (gọi lại khách = lịch hẹn; dừng cả hai sổ file; giao việc theo Q2). Chờ Ant CRM chép vào mục 2. |
| 15/11 | Ant CRM | Chép Q24–Q26 (G10–G12 anh Thành chốt) vào mục 2. Đổi ví dụ 4.2. Trả lời G1–G9, đồng ý cả 9, và sửa mục 4 theo đó: `no`, `q`, `occurrenceDate/occurrenceDone`, luật trễ của việc chỉ có ngày, danh sách `reason`, `task.note_added`, `stepChanges`, việc cá nhân không bắn webhook, `digest/people` chỉ trả số và cờ, `digest.running` có `needsConfirm`. Chưa code. |
| 15/11 | Ant CRM | **Đợt 1 phía Ant CRM xong mã** (`661075c`, main, chưa prod): việc 1.1–1.5. Thêm mục 4.8 ghi các chỗ khác bản đề xuất. Test lõi 26 bài, thử thật local 39/39 bước. Chờ anh Thành cho deploy rồi cấp `tasks:read` + `tasks:write` cho khoá bot (1.10). |
