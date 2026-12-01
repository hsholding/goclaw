package i18n

// Messages of the A&K document for HS Studio (package hsstudio/kienthuc): the
// morning message asking the owner to approve the day's draft.
const (
	MsgKTDraftHead     = "kienthuc.draft.head"     // "📄 **A&K document for HS Studio** · draft %s"
	MsgKTDraftFirst    = "kienthuc.draft.first"    // first version: how to see it whole
	MsgKTDraftSince    = "kienthuc.draft.since"    // "New since version %d, the one in use:"
	MsgKTDraftNewsHead = "kienthuc.draft.newshead" // "%d market news items:"
	MsgKTDraftFigures  = "kienthuc.draft.figures"  // the official figures change
	MsgKTWarnHead      = "kienthuc.warn.head"      // "Please check:"
	MsgKTWarnPhone     = "kienthuc.warn.phone"     // a phone number in section %s
	MsgKTWarnEmail     = "kienthuc.warn.email"     // an e-mail address in section %s
	MsgKTWarnBanned    = "kienthuc.warn.banned"    // banned phrase %s in section %s
	MsgKTWarnCart      = "kienthuc.warn.cart"      // cart unreadable; section as in version %d
	MsgKTWarnCartNone  = "kienthuc.warn.cartnone"  // cart unreadable and no earlier version
	MsgKTDraftTail     = "kienthuc.draft.tail"     // how to approve or change it
)

func init() {
	register(LocaleEN, map[string]string{
		MsgKTDraftHead:     "📄 **A&K document for HS Studio** · draft %s",
		MsgKTDraftFirst:    "This is the first version. Message me \"show the document\" to read it whole before you approve.",
		MsgKTDraftSince:    "New since version %d, the one HS Studio uses now:",
		MsgKTDraftNewsHead: "%d market news items:",
		MsgKTDraftFigures:  "⚠️ The official figures change:",
		MsgKTWarnHead:      "Please check:",
		MsgKTWarnPhone:     "a phone number in «%s»",
		MsgKTWarnEmail:     "an e-mail address in «%s»",
		MsgKTWarnBanned:    "«%s» in «%s», which must never go into a video",
		MsgKTWarnCart:      "the cart could not be read; that section stays as in version %d",
		MsgKTWarnCartNone:  "the cart could not be read; the file says there are no cart figures",
		MsgKTDraftTail:     "Reply \"duyệt\" and HS Studio gets this version at its next pull. To drop a news item or change a section, just tell me, e.g. \"drop item 2\".",
	})
	register(LocaleVI, map[string]string{
		MsgKTDraftHead:     "📄 **Tài liệu A&K cho HS Studio** · bản nháp %s",
		MsgKTDraftFirst:    "Đây là bản đầu tiên. Anh nhắn \"cho xem tài liệu\" để đọc cả file trước khi duyệt.",
		MsgKTDraftSince:    "Mới so với bản %d HS Studio đang dùng:",
		MsgKTDraftNewsHead: "%d tin thị trường:",
		MsgKTDraftFigures:  "⚠️ Số liệu chuẩn đổi:",
		MsgKTWarnHead:      "Cần anh xem:",
		MsgKTWarnPhone:     "có số điện thoại ở phần «%s»",
		MsgKTWarnEmail:     "có địa chỉ email ở phần «%s»",
		MsgKTWarnBanned:    "có cụm «%s» ở phần «%s», cụm này không được đưa vào video",
		MsgKTWarnCart:      "không đọc được giỏ hàng, phần giỏ hàng giữ như bản %d",
		MsgKTWarnCartNone:  "không đọc được giỏ hàng, file ghi là chưa có số giỏ hàng",
		MsgKTDraftTail:     "Anh trả \"duyệt\" thì HS Studio lấy bản này ở lần kéo tới. Muốn bỏ tin nào hay sửa phần nào thì nhắn em, ví dụ \"bỏ tin số 2\".",
	})
	register(LocaleZH, map[string]string{
		MsgKTDraftHead:     "📄 **HS Studio 的 A&K 项目资料** · 草稿 %s",
		MsgKTDraftFirst:    "这是第一版。批准前可发送“查看资料”阅读全文。",
		MsgKTDraftSince:    "与 HS Studio 正在使用的第 %d 版相比，新增：",
		MsgKTDraftNewsHead: "%d 条市场新闻：",
		MsgKTDraftFigures:  "⚠️ 官方数据有变动：",
		MsgKTWarnHead:      "请检查：",
		MsgKTWarnPhone:     "«%s» 部分有电话号码",
		MsgKTWarnEmail:     "«%s» 部分有电子邮箱",
		MsgKTWarnBanned:    "«%[2]s» 部分出现 «%[1]s»，该内容不得用于视频",
		MsgKTWarnCart:      "无法读取房源表，该部分沿用第 %d 版",
		MsgKTWarnCartNone:  "无法读取房源表，文件中暂无房源数据",
		MsgKTDraftTail:     "回复“duyệt”后，HS Studio 下次拉取即使用此版本。如需删除某条新闻或修改某部分，直接告诉我，例如“删除第 2 条”。",
	})
}
