package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/antcrm"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// CRMToolName is the tool that answers questions about customers in Ant CRM.
const CRMToolName = "crm_customers"

// crmListLimit bounds one listing. Longer than this stops being an answer.
const crmListLimit = 15

// CRMDeps are the collaborators wired in at gateway start-up.
type CRMDeps struct {
	Client *antcrm.Client
}

// CRMTool reads the Ant CRM customer module on behalf of the person talking
// to the bot.
//
// Two things are enforced here in code rather than left to the model:
//
//   - WHO is asking comes from the verified sender
//     (store.VerifiedPersonFromContext). There is no parameter for it, so a
//     message saying "anh Thành đây" changes nothing.
//   - WHAT they may see is decided by Ant CRM, which applies that person's own
//     permissions. This tool never widens them, and never caches them: a
//     permission removed in the CRM takes effect on the next question.
type CRMTool struct {
	deps CRMDeps
}

func NewCRMTool(deps CRMDeps) *CRMTool { return &CRMTool{deps: deps} }

func (t *CRMTool) Name() string { return CRMToolName }

func (t *CRMTool) Description() string {
	return "Customers in the company CRM: who is looking after them, which stage of the " +
		"sales pipeline they are at, when they were last in contact and what is scheduled next. " +
		"Reads answer \"how is customer X doing\", \"how many customers does <colleague> have\", " +
		"\"what have I got on today\". Writes record what somebody tells you: move a customer along " +
		"the pipeline, hand one to a colleague, book a callback, or file a note against the record " +
		"so everybody opening the CRM sees it."
}

func (t *CRMTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{
					"list", "get", "stages", "appointments", "export",
					"set_stage", "assign", "add_carer", "note", "schedule", "reschedule", "enter_by_phone", "enter",
				},
				"description": "Reading — list: customers, optionally narrowed (no notes). get: one customer in full, with " +
					"their recent notes and history read live from the CRM — the only way to know what was recorded. " +
					"stages: the sales pipeline. appointments: what is coming up for the person asking. " +
					"export: an Excel file of EVERY customer the person may see (or one salesperson's, with assignee), " +
					"with the latest note of each, a summary sheet and one sheet per salesperson, sent in the chat — " +
					"use it for any request to export, download or send a customer list as a file; private chat only. " +
					"Changing — set_stage: move a customer along the pipeline. assign: hand a customer to a " +
					"colleague. add_carer: put a colleague alongside the current one. note: record what the " +
					"person just told you against the customer. schedule: book a callback. " +
					"reschedule: MOVE an appointment that already exists, or mark it done or cancelled. " +
					"enter_by_phone: bring a phone number into the CRM. " +
					"enter: bring a customer who has LEFT the CRM back into it, by id — only after asking them.",
			},
			"page": map[string]any{
				"type": "integer",
				"description": "For list: which page of results, 1 first. A list stops at " + fmt.Sprint(crmListLimit) +
					" customers; when the result says more exist, ask for page 2, 3… with the same filters to read them all " +
					"(for an export, a count per salesperson, anything that needs the whole list). Never split a list by phone prefix.",
			},
			"stage": map[string]any{
				"type":        "string",
				"description": "For set_stage: the pipeline step by name, for example \"đã báo giá\". Checked against the real list.",
			},
			"colleague": map[string]any{
				"type":        "string",
				"description": "For assign and add_carer: the colleague, by name. A name matching two people is refused.",
			},
			"previous_owner": map[string]any{
				"type":        "string",
				"enum":        []string{"cocare", "remove"},
				"description": "For assign: keep the previous owner on as a joint carer, or take them off. Default is the CRM's own.",
			},
			"reason": map[string]any{
				"type": "string",
				"description": "For assign: why, recorded on the customer. " +
					"A marketing number a leader is handing out goes through crm_leads distribute, never assign: " +
					"assign skips the 10- and 30-minute follow-up and the evening report.",
			},
			"text": map[string]any{
				"type": "string",
				"description": "For note: what to record against the customer. " +
					"For schedule and reschedule: the detail of the meeting — what it is about, what the customer " +
					"asked, what to bring or check, anything agreed. Whoever opens the appointment in the CRM sees " +
					"only this, so write what a colleague covering for them would need.",
			},
			"at": map[string]any{
				"type":        "string",
				"description": "For schedule: when, as YYYY-MM-DD HH:MM in local time. Say out loud which day you understood.",
			},
			"title": map[string]any{
				"type": "string",
				"description": "For schedule: one line naming the customer and the purpose, e.g. \"Gọi tư vấn Thuy Nguyen\". " +
					"It is what the reminder leads with.",
			},
			"type": map[string]any{
				"type":        "string",
				"enum":        []string{"call", "message", "meeting", "follow_up"},
				"description": "For schedule: what kind of contact. Default call.",
			},
			"duration_minutes": map[string]any{
				"type":        "number",
				"description": "For schedule: how long to set aside.",
			},
			"appointment": map[string]any{
				"type": "string",
				"description": "For reschedule: the appointment id. Leave it out and pass customer instead to move that customer's open appointment. " +
					"For note: file the note against that meeting, so opening the appointment shows what happened at it.",
			},
			"status": map[string]any{
				"type":        "string",
				"enum":        []string{"done", "cancelled"},
				"description": "For reschedule: close the appointment off instead of moving it.",
			},
			"confirmed": map[string]any{
				"type": "boolean",
				"description": "For assign and add_carer: the first call (without it) only describes the change. Set true " +
					"only after the person's NEXT message agrees — the tool refuses a confirmation in the same turn as the preview. " +
					"For note: only after the tool asked which customer and the person's next message said yes to the one offered.",
			},
			"force": map[string]any{
				"type":        "boolean",
				"description": "For schedule: book a second appointment even though one is already open. Only when they genuinely need two separate meetings — a change of time is reschedule, not this.",
			},
			"hours": map[string]any{
				"type":        "number",
				"description": "For appointments: how far ahead to look. Default 24.",
			},
			"phone": map[string]any{
				"type":        "string",
				"description": "For enter_by_phone: the customer's number.",
			},
			"name": map[string]any{
				"type":        "string",
				"description": "For enter_by_phone: the customer's name, needed when the number is new.",
			},
			"search": map[string]any{
				"type":        "string",
				"description": "For list: a name or phone number to narrow by.",
			},
			"assignee": map[string]any{
				"type": "string",
				"description": "For list: a colleague's name, to ask what they are looking after. " +
					"Leave empty for everything the person asking may see.",
			},
			"customer": map[string]any{
				"type": "string",
				"description": "Which customer: the id from a previous listing, or the customer number people say (\"khách 1019\" → \"1019\", digits only). " +
					"For note: the customer the person named in THIS message. Never one picked from older chat — if they did not " +
					"say, the tool asks them.",
			},
		},
		"required": []string{"action"},
	}
}

func (t *CRMTool) Execute(ctx context.Context, args map[string]any) *Result {
	if t.deps.Client == nil || !t.deps.Client.Configured() {
		return ErrorResult(CRMToolName + ": not available on this gateway")
	}
	// Identity comes from the contact merge the system performed on the
	// platform sender id — never from anything in the message.
	caller := store.VerifiedPersonFromContext(ctx)
	if caller == nil || caller.UserID == "" {
		return ErrorResult("this run has no verified sender, so there is nobody to read the CRM for; " +
			"CRM tools only work in a conversation with a person the system recognises")
	}

	// The CRM is for the organisation's own people. Somebody filed as
	// external is refused here, whatever the CRM side has them linked to.
	if !caller.Internal() {
		slog.Warn("security.crm.external_person_refused", "person", caller.UserID, "group", caller.ExternalGroup)
		return ErrorResult("the CRM is only for people inside the company, and this person is filed as external. " +
			"Tell them plainly that you cannot look this up for them; do not retry.")
	}

	action := strings.TrimSpace(strings.ToLower(asString(args["action"])))
	switch action {
	case "list":
		return t.list(ctx, caller.UserID, args)
	case "get":
		return t.get(ctx, caller.UserID, args)
	case "stages":
		return t.stages(ctx)
	case "export":
		return t.export(ctx, caller.UserID, args)
	case "appointments":
		return t.appointments(ctx, caller.UserID, args)
	}
	if writeActions[action] {
		return t.executeWrite(ctx, caller.UserID, action, args)
	}
	return ErrorResult("unknown action — use list, get, stages, appointments, export, " +
		"set_stage, assign, add_carer, note, schedule, enter_by_phone or enter")
}

func (t *CRMTool) list(ctx context.Context, person string, args map[string]any) *Result {
	q := antcrm.CustomerQuery{
		Search: asString(args["search"]),
		Limit:  crmListLimit,
	}
	pageNo := max(intArg(args, "page", 1), 1)
	q.Offset = (pageNo - 1) * crmListLimit

	// A colleague's name is resolved against the CRM staff list, and a name
	// that matches two people is refused rather than guessed at — filing work
	// against the wrong person is not a mistake a retry undoes.
	who := asString(args["assignee"])
	if who != "" {
		id, err := t.resolveStaff(ctx, who)
		if err != nil {
			return ErrorResult(err.Error())
		}
		q.AssigneeID = id
	}

	page, err := t.deps.Client.ListCustomers(ctx, person, q)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}

	// Somebody searched by name or phone and nothing came back. Before
	// telling them "no such customer" — the answer that sent the bot wrong
	// three different ways — look again among the customers who have left
	// the CRM. They are still in the address book and the chat; only the
	// CRM has let them go.
	exited := false
	if len(page.Items) == 0 && q.Search != "" {
		q.IncludeExited = true
		if wider, err2 := t.deps.Client.ListCustomers(ctx, person, q); err2 == nil && len(wider.Items) > 0 {
			page, exited = wider, true
		}
	}

	items := make([]map[string]any, 0, len(page.Items))
	for _, c := range page.Items {
		items = append(items, summariseCustomer(c, false, person))
	}
	// Ant CRM answers as the person asking, not as the bot: a salesperson
	// sees only the customers they are allowed to see. The count that comes
	// back is therefore "what this person may see", never "what exists" —
	// and reporting the one as the other is how a salesperson asking about
	// their manager's pipeline gets a confidently wrong number with nothing
	// in the answer to warn them.
	resp := map[string]any{
		"customers": items,
		"count":     page.Pagination.Total,
		"scope": fmt.Sprintf(
			"Số này là số khách mà %s được CRM cho phép xem, KHÔNG phải tổng số khách trong CRM.",
			person),
		"notes": "Danh sách không kèm ghi chú. Muốn biết khách đã được ghi chú hay cập nhật chưa thì gọi get cho khách đó — " +
			"đừng đoán từ danh sách.",
	}
	if who != "" {
		shared := 0
		for _, c := range page.Items {
			if relationOf(c, person) == "cham_cung" {
				shared++
			}
		}
		w := fmt.Sprintf(
			"TUYỆT ĐỐI không nói %q có %d khách. CRM chỉ trả về phần %s được phép xem — "+
				"người đó có thể còn nhiều khách khác mà %s không thấy.",
			who, page.Pagination.Total, person, person)
		switch {
		case shared == len(page.Items) && shared > 0:
			// Everything they can see here is shared care. That is not a
			// smaller version of the colleague's list; it is a different
			// thing, and saying it plainly is also the friendlier answer.
			w += fmt.Sprintf(" Tất cả %d khách này là khách anh/chị đang CHĂM CÙNG với %s — "+
				"hãy nói đúng như vậy, đừng nói đây là danh sách khách của %s.", shared, who, who)
		case shared > 0:
			w += fmt.Sprintf(" Trong đó %d khách là khách anh/chị đang chăm cùng với %s; "+
				"nói rõ phần nào là chăm cùng.", shared, who)
		default:
			w += fmt.Sprintf(" Phải trả lời theo kiểu \"trong số khách anh/chị xem được, "+
				"có N khách do %s phụ trách\".", who)
		}
		resp["warning"] = w
	}
	if hidePhones(ctx, items...) {
		resp["privacy"] = groupPrivacyNote
	}
	if page.Pagination.HasMore {
		resp["shown"] = len(items)
		resp["page"] = pageNo
		resp["note"] = fmt.Sprintf("page %d of the list; call list again with page %d and the same filters for the next %d", pageNo, pageNo+1, crmListLimit)
	} else if pageNo > 1 {
		resp["page"] = pageNo
		resp["note"] = "last page"
	}
	if exited {
		resp["say"] = "Tìm bình thường không ra vì những khách này ĐÃ RA khỏi CRM. " +
			"Đừng nói \"không có khách này\" — nói rõ khách có, đã ra ngày nào và vì sao."
	}
	// A long list is not an answer. Above a handful, hand the model the
	// shape of an answer instead and tell it to use that shape.
	if page.Pagination.Total > crmDigestFrom {
		resp["digest"] = buildDigest(page.Items, page.Pagination.Total, time.Now())
		resp["format"] = fmt.Sprintf(
			"Có %d khách — ĐỪNG liệt kê hết. Trả lời theo `digest`: tổng số, "+
				"chia theo giai đoạn trên một dòng, rồi 3-5 khách trong `needs_attention` "+
				"kèm lý do. KHÔNG kèm link hồ sơ trong danh sách dài — chỉ kèm link khi "+
				"nói về một khách cụ thể. Kết bằng một dòng nhỏ gợi ý cách lọc hẹp hơn "+
				"(theo giai đoạn, theo người phụ trách, hoặc hỏi tên một khách).",
			page.Pagination.Total)
	}
	out, _ := json.Marshal(resp)
	return SilentResult(string(out))
}

func (t *CRMTool) get(ctx context.Context, person string, args map[string]any) *Result {
	id := asString(args["customer"])
	if id == "" {
		return ErrorResult("which customer? pass the id from a listing")
	}
	c, err := t.deps.Client.GetCustomer(ctx, person, id)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	one := summariseCustomer(*c, true, person)
	if hidePhones(ctx, one) {
		one["privacy"] = groupPrivacyNote
	}
	t.addHistory(ctx, person, *c, one)
	out, _ := json.Marshal(one)
	return SilentResult(string(out))
}

func (t *CRMTool) stages(ctx context.Context) *Result {
	stages, err := t.deps.Client.Stages(ctx)
	if err != nil {
		return ErrorResult(crmErrorText(err))
	}
	out, _ := json.Marshal(map[string]any{"stages": stages})
	return SilentResult(string(out))
}

// resolveStaff turns a typed name into one CRM user id.
func (t *CRMTool) resolveStaff(ctx context.Context, typed string) (string, error) {
	users, err := t.deps.Client.Users(ctx)
	if err != nil {
		return "", fmt.Errorf("%s", crmErrorText(err))
	}
	people := make([]DirectoryPerson, 0, len(users))
	for _, u := range users {
		if !u.IsActive {
			continue
		}
		people = append(people, DirectoryPerson{Code: u.ID, Name: u.FullName})
	}
	// ResolvePerson refuses an ambiguous name and names the candidates, which
	// is what lets the bot ask instead of picking.
	p, err := ResolvePerson(people, typed)
	if err != nil {
		return "", err
	}
	return p.Code, nil
}

// summariseCustomer renders a customer for the model, with names rather than
// ids wherever a person can read one.
// relationOf says how the person asking is connected to this customer.
//
// It exists because of the shape of the permission rules: a salesperson may
// see a customer either because it is theirs, or because they share the care
// of it with somebody senior. Those two read completely differently to the
// person being answered — "khách của anh" versus "khách anh đang chăm cùng
// với anh Thành" — and the raw listing does not distinguish them.
func relationOf(c antcrm.CRMCustomer, asker string) string {
	if asker == "" {
		return ""
	}
	if c.Assignee != nil && strings.EqualFold(c.Assignee.PersonCode, asker) {
		return "phu_trach"
	}
	for _, m := range c.CungCham {
		if strings.EqualFold(m.PersonCode, asker) {
			return "cham_cung"
		}
	}
	return ""
}

// exitReasonText turns the CRM's reason code into something a person reads.
func exitReasonText(code string) string {
	switch code {
	case "nham":
		return "nhập nhầm"
	case "khong-nhu-cau":
		return "không có nhu cầu"
	case "spam":
		return "spam"
	case "trung":
		return "trùng khách"
	case "khac":
		return "lý do khác"
	default:
		return code
	}
}

func summariseCustomer(c antcrm.CRMCustomer, full bool, asker string) map[string]any {
	m := map[string]any{
		"id":   c.ID,
		"name": c.Name(),
		"link": antcrm.CustomerLink(c.ProfileURL, c.ID),
	}
	if c.CustomerNo != nil {
		// What people say back: "khách 1019". It is accepted wherever a
		// customer id is.
		m["number"] = *c.CustomerNo
	}
	if c.Phone != "" {
		m["phone"] = c.Phone
	}
	if c.CRMStatus != nil {
		m["stage"] = c.CRMStatus.Name
	}
	// A customer taken out of the CRM is not gone — they are still in the
	// address book, the chat and the notes. Their stage and assignee are
	// what they WERE, so they must never be read out as current.
	if !c.InCRM {
		m["in_crm"] = false
		left := map[string]any{}
		if c.CRMExitedAt != nil {
			left["on"] = c.CRMExitedAt.In(antcrm.Zone).Format("02/01/2006")
		}
		if c.CRMExitReason != nil {
			left["reason"] = exitReasonText(*c.CRMExitReason)
		}
		m["left_crm"] = left
		m["say"] = "Khách này ĐÃ RA khỏi CRM. Nói rõ ngày ra và lý do. " +
			"Đừng đọc bước bán hàng hay người phụ trách như thể khách còn trong CRM — " +
			"đó là trạng thái lúc ra."
	}
	if c.Assignee != nil {
		m["assignee"] = c.Assignee.FullName
	} else {
		m["assignee"] = nil
	}
	if rel := relationOf(c, asker); rel != "" {
		m["your_role"] = rel
	}
	if c.LastInboundAt != nil {
		m["customer_last_wrote"] = c.LastInboundAt.In(antcrm.Zone).Format("15:04 02/01/2006")
	}
	if c.LastOutboundAt != nil {
		m["we_last_wrote"] = c.LastOutboundAt.In(antcrm.Zone).Format("15:04 02/01/2006")
	}
	if c.NextAppointment != nil {
		m["next_appointment"] = c.NextAppointment.In(antcrm.Zone).Format("15:04 02/01/2006")
	}
	if !full {
		return m
	}
	if c.Nhom != nil {
		m["group"] = c.Nhom.Name
	}
	if c.DuAn != nil {
		m["project"] = c.DuAn.Name
	}
	if c.CRMEnteredAt != nil {
		m["in_crm_since"] = c.CRMEnteredAt.In(antcrm.Zone).Format("02/01/2006")
	}
	if len(c.CungCham) > 0 {
		var carers []string
		for _, m2 := range c.CungCham {
			carers = append(carers, m2.FullName)
		}
		m["shared_care"] = carers
	}
	return m
}

// crmErrorText turns a refusal from the CRM into something the model can
// relay. The distinction that matters most is "you were never given access to
// the bot" versus "you lack this particular permission" — they send the
// person to two different places.
// crmConflictDetail repeats what the CRM said about an exited customer,
// including the id the bot needs to offer to bring them back.
func crmConflictDetail(err error) string {
	var ae *antcrm.APIError
	if !errors.As(err, &ae) {
		return ""
	}
	out := strings.TrimSpace(ae.Message)
	if id, ok := ae.Details["customerId"].(string); ok && id != "" {
		out += fmt.Sprintf(" (customer id: %s)", id)
	}
	return out
}

func crmErrorText(err error) string {
	switch {
	case antcrm.IsCode(err, antcrm.CodeActorNotLinked):
		return "This person has not been given CRM access through the bot yet. " +
			"Tell them to ask the owner to switch it on in the CRM's API settings. Do not retry."
	case antcrm.IsCode(err, antcrm.CodeActingPersonNeeded):
		return "The gateway did not send who is asking — this is a bug on our side, not something the person did."
	case antcrm.IsCode(err, antcrm.CodeForbiddenActor):
		switch antcrm.DetailReason(err) {
		case "inactive":
			return "This person's CRM account is switched off. Do not retry."
		case "missing_grant":
			return "This person does not have that permission in the CRM. Say so plainly and do not retry."
		case "privileged_actor":
			return "The CRM refuses changes made on behalf of a full-access account. Ask them to do it on the CRM screen."
		default:
			return "The CRM refused this for this person. Do not retry."
		}
	case antcrm.IsCode(err, antcrm.CodeForbiddenScope):
		return "This gateway's CRM key does not carry the permission for that. Report it; do not retry."
	case antcrm.IsCode(err, antcrm.CodeConflict) && antcrm.DetailReason(err) == "not_in_crm":
		// The customer plainly exists — they are in the address book, the
		// chat and the notes. Only the CRM has let them go. Saying "no such
		// customer" here is the single most confusing answer available.
		return "KHÔNG phải không có khách này. " + crmConflictDetail(err) +
			" Nói nguyên văn cho người hỏi, rồi hỏi \"Anh/chị có muốn đưa khách trở lại CRM không?\". " +
			"Họ đồng ý thì gọi action=\"enter\" với customer là id ở trên, rồi làm tiếp việc lúc nãy. " +
			"TUYỆT ĐỐI không tự đưa khách trở lại khi chưa hỏi."
	case antcrm.InProgress(err):
		return "The CRM is still recording the first attempt of this. It WILL go through — do not send it again. " +
			"Tell them it is being saved."
	case antcrm.DetailReason(err) == "idempotency_key_reused":
		return "The CRM saw two different changes under one request id — a bug on our side. Nothing was written; report it."
	case isTimeout(err):
		// The request left; nobody knows whether it arrived. Sending a write
		// again on a guess is how one note becomes two.
		return "The CRM did not answer in time. If this was a change, it MAY have gone through — do not send it again. " +
			"Say so, and suggest opening the record to check."
	case antcrm.IsCode(err, antcrm.CodeNotFound):
		return "No such customer, or it is outside what this person may see."
	}
	return "The CRM could not answer: " + err.Error()
}

// isTimeout reports whether a call was abandoned waiting for an answer.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
