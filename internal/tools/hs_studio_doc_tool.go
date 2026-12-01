package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/hsstudio/kienthuc"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// HSStudioDocToolName is the tool over the A&K document HS Studio pulls.
const HSStudioDocToolName = "hs_studio_doc"

// HSStudioDocDeps are what the tool needs.
type HSStudioDocDeps struct {
	Doc *kienthuc.Doc
	// Probe opens a news link and checks it is a real page about the title.
	// Nil skips the check (tests).
	Probe func(ctx context.Context, link, title string) error
}

// HSStudioDocTool lets the owner read, change and approve the A&K document
// for HS Studio, and lets the unattended morning run file market news.
//
// Who may do what is decided here, from the system-verified sender: the owner
// (a grant level) may do everything; a background run with no person behind
// it may only read the status, file news and rebuild the draft. Approving is
// never open to a background run: only the owner's own message approves.
type HSStudioDocTool struct{ deps HSStudioDocDeps }

func NewHSStudioDocTool(deps HSStudioDocDeps) *HSStudioDocTool {
	if deps.Doc == nil {
		return nil
	}
	return &HSStudioDocTool{deps: deps}
}

func (t *HSStudioDocTool) Name() string { return HSStudioDocToolName }

func (t *HSStudioDocTool) Description() string {
	return "The A&K Tower project document HS Studio (the company's video system) pulls to suggest video topics and write scripts. " +
		"It is built from fixed sections, today's sales cart and market news with sources; every morning the owner gets a draft " +
		"and only a version he approves reaches HS Studio. " +
		"Actions: status; show (one section, or \"draft\" for the whole file as it would read); add_news (the morning market-news run); " +
		"remove_news (by url or by its number in the draft message); set_section (replace one fixed section's whole text); " +
		"build (make a fresh draft and get the approval message); approve (the owner said \"duyệt\"/ok to the draft). " +
		"Only the owner may show, change or approve; never approve on anybody else's word."
}

func (t *HSStudioDocTool) Parameters() map[string]any {
	topics := make([]string, 0, len(kienthuc.Topics))
	for _, tp := range kienthuc.Topics {
		topics = append(topics, tp.Key)
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"status", "show", "add_news", "remove_news", "set_section", "build", "approve"},
			},
			"section": map[string]any{
				"type":        "string",
				"description": "show / set_section: one of " + strings.Join(kienthuc.Sections, ", ") + ". show also takes \"draft\" for the whole file.",
			},
			"text": map[string]any{
				"type":        "string",
				"description": "set_section: the section's complete new text in markdown (bullets, tables, ### sub-headings). It replaces the old text entirely, so start from what show returned.",
			},
			"url": map[string]any{
				"type":        "string",
				"description": "remove_news: the news item's link.",
			},
			"number": map[string]any{
				"type":        "number",
				"description": "remove_news: the item's number in the draft message (1, 2, …) when the owner names it that way.",
			},
			"items": map[string]any{
				"type":        "array",
				"description": fmt.Sprintf("add_news: at most %d items a day. Each must come from a page you opened with web_fetch.", kienthuc.MaxNewsPerDay),
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"topic":   map[string]any{"type": "string", "enum": topics},
						"title":   map[string]any{"type": "string", "description": "The article's headline, in Vietnamese."},
						"summary": map[string]any{"type": "string", "description": "One or two sentences of what it says that matters for selling apartments at A&K Tower. Figures exactly as the page gives them."},
						"source":  map[string]any{"type": "string", "description": "The newspaper, bank, agency or research firm, e.g. \"VnExpress\", \"Ngân hàng Nhà nước\", \"CBRE Việt Nam\"."},
						"url":     map[string]any{"type": "string", "description": "The article's own link (not a search page, not a home page)."},
						"date":    map[string]any{"type": "string", "description": "The article's own date, yyyy-mm-dd."},
					},
					"required": []string{"topic", "title", "summary", "source", "url", "date"},
				},
			},
		},
		"required": []string{"action"},
	}
}

func (t *HSStudioDocTool) Execute(ctx context.Context, args map[string]any) *Result {
	action := strings.ToLower(strings.TrimSpace(asString(args["action"])))
	caller := store.VerifiedPersonFromContext(ctx)
	owner := caller != nil && isGrantLevel(caller.Level)
	background := !owner && store.IsBackgroundRun(ctx)

	allowed := owner
	switch action {
	case "status", "add_news", "build":
		allowed = owner || background
	}
	if !allowed {
		who := "an unverified sender"
		if caller != nil {
			who = caller.UserID
		}
		slog.Warn("security.hs_studio_doc.denied", "caller", who, "sender_id", store.SenderIDFromContext(ctx), "action", action)
		return ErrorResult("only the owner can read, change or approve the HS Studio document. Nothing was changed. " +
			"Say so plainly; do not offer to do it another way.")
	}

	doc := t.deps.Doc
	switch action {
	case "status":
		return t.status(ctx)
	case "show":
		section := strings.TrimSpace(asString(args["section"]))
		if section == "" || strings.EqualFold(section, "draft") || strings.EqualFold(section, "all") {
			if _, err := doc.Build(ctx, false); err != nil {
				return docError(err)
			}
			md, err := doc.Preview(ctx)
			if err != nil {
				return docError(err)
			}
			return NewResult("The whole file as HS Studio would get it once approved:\n\n" + md)
		}
		name, text, err := doc.Section(ctx, section)
		if err != nil {
			return docError(err)
		}
		if text == "" {
			text = "(empty)"
		}
		return NewResult(fmt.Sprintf("Section «%s» as it stands now:\n\n%s", name, text))
	case "add_news":
		return t.addNews(ctx, args["items"])
	case "remove_news":
		link := strings.TrimSpace(asString(args["url"]))
		if link == "" {
			if n, ok := args["number"].(float64); ok && n >= 1 {
				st, err := doc.Status(ctx)
				if err != nil {
					return docError(err)
				}
				if st.Draft == nil || int(n) > len(st.Draft.News) {
					return ErrorResult("there is no news item with that number in the current draft; ask which one, or use its link")
				}
				link = st.Draft.News[int(n)-1].URL
			}
		}
		if link == "" {
			return ErrorResult("remove_news needs the item's url or its number in the draft message")
		}
		item, err := doc.RemoveNews(ctx, link)
		if err != nil {
			return docError(err)
		}
		return t.redraft(ctx, fmt.Sprintf("Removed «%s». ", item.Title))
	case "set_section":
		section := strings.TrimSpace(asString(args["section"]))
		text := asString(args["text"])
		if section == "" || strings.TrimSpace(text) == "" {
			return ErrorResult("set_section needs the section and its complete new text")
		}
		if err := doc.SetSection(ctx, section, text); err != nil {
			return docError(err)
		}
		return t.redraft(ctx, "Section saved; it reaches HS Studio only with the next approval. ")
	case "build":
		dr, err := doc.Build(ctx, true)
		if err != nil {
			return docError(err)
		}
		st, err := doc.Status(ctx)
		if err != nil {
			return docError(err)
		}
		if dr.Empty {
			return NewResult("Nothing changed since the approved version; there is nothing to approve.")
		}
		return NewResult("Draft rebuilt. Show the owner this message as it is:\n\n" + kienthuc.DraftText("vi", dr, st.Approved))
	case "approve":
		name := caller.DisplayName
		if name == "" {
			name = caller.UserID
		}
		v, err := doc.Approve(ctx, caller.UserID, name)
		if err != nil {
			return docError(err)
		}
		return NewResult(fmt.Sprintf("Version %d approved (%d KB). HS Studio gets it at its next pull: every morning at 07:00 and before each topic run. "+
			"Tell the owner in one short sentence.", v.No, len(v.MD)/1024+1))
	}
	return ErrorResult("action must be one of status, show, add_news, remove_news, set_section, build, approve")
}

func (t *HSStudioDocTool) redraft(ctx context.Context, lead string) *Result {
	dr, err := t.deps.Doc.Build(ctx, false)
	if err != nil {
		return docError(err)
	}
	st, err := t.deps.Doc.Status(ctx)
	if err != nil {
		return docError(err)
	}
	if dr.Empty {
		return NewResult(lead + "The draft is now the same as the approved version: nothing to approve.")
	}
	return NewResult(lead + "Show the owner the updated draft as it is:\n\n" + kienthuc.DraftText("vi", dr, st.Approved))
}

func (t *HSStudioDocTool) status(ctx context.Context) *Result {
	st, err := t.deps.Doc.Status(ctx)
	if err != nil {
		return docError(err)
	}
	out := map[string]any{"news_items": st.News}
	if st.Approved != nil {
		out["approved"] = map[string]any{
			"version": st.Approved.No, "by": st.Approved.ByName,
			"at": st.Approved.At.Format("15:04 02/01/2006"), "kb": len(st.Approved.MD)/1024 + 1,
		}
	} else {
		out["approved"] = "none yet: HS Studio gets nothing until the owner approves a first version"
	}
	if st.Draft != nil {
		d := map[string]any{"date": st.Draft.Date, "news": len(st.Draft.News), "sections_changed": st.Draft.Changed}
		if st.Draft.SentAt != nil {
			d["sent_to_owner"] = st.Draft.SentAt.Format("15:04 02/01")
		}
		out["draft"] = d
	}
	if st.Pull != nil {
		out["hs_studio_last_pull"] = map[string]any{"at": st.Pull.At.Format("15:04 02/01"), "http": st.Pull.Status}
	} else {
		out["hs_studio_last_pull"] = "none since the gateway started"
	}
	b, _ := json.Marshal(out)
	return NewResult(string(b))
}

func (t *HSStudioDocTool) addNews(ctx context.Context, raw any) *Result {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return ErrorResult("add_news needs items")
	}
	if len(list) > kienthuc.MaxNewsPerDay {
		list = list[:kienthuc.MaxNewsPerDay]
	}
	var items []kienthuc.NewsItem
	refused := map[string]string{}
	for _, r := range list {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		it := kienthuc.NewsItem{
			Topic: asString(m["topic"]), Title: asString(m["title"]), Summary: asString(m["summary"]),
			Source: asString(m["source"]), URL: strings.TrimSpace(asString(m["url"])), Date: asString(m["date"]),
		}
		if t.deps.Probe != nil && it.URL != "" {
			if err := t.deps.Probe(ctx, it.URL, it.Title); err != nil {
				refused[it.URL] = err.Error()
				continue
			}
		}
		items = append(items, it)
	}
	var added []kienthuc.NewsItem
	if len(items) > 0 {
		var more map[string]string
		var err error
		added, more, err = t.deps.Doc.AddNews(ctx, items)
		if err != nil {
			return docError(err)
		}
		for k, v := range more {
			refused[k] = v
		}
	}
	out := map[string]any{"added": len(added), "refused": refused}
	if len(added) > 0 {
		out["note"] = "Saved. They go to the owner in the morning draft; nothing reaches HS Studio before he approves."
	}
	b, _ := json.Marshal(out)
	return NewResult(string(b))
}

func docError(err error) *Result {
	switch {
	case errors.Is(err, kienthuc.ErrNoDraft):
		return ErrorResult("there is no draft waiting; use action build to make one")
	case errors.Is(err, kienthuc.ErrNothingNew):
		return ErrorResult("nothing changed since the approved version, so there is nothing to approve")
	case errors.Is(err, kienthuc.ErrNoSection):
		return ErrorResult("no such section; the sections are: " + strings.Join(kienthuc.Sections, ", "))
	case errors.Is(err, kienthuc.ErrEmptyBase):
		return ErrorResult("the fixed sections are empty, so there is no document yet. Tell the owner it has not been set up.")
	case errors.Is(err, kienthuc.ErrTooLarge):
		return ErrorResult("the file would be over 1 MB; shorten a section before approving")
	case errors.Is(err, kienthuc.ErrNewsMissing):
		return ErrorResult("no news item with that link")
	}
	return ErrorResult("hs_studio_doc: " + err.Error())
}

// ProbeArticle opens a news link the way web_fetch does and checks that it
// answers with a page that carries most of the title's words. It catches the
// two ways a model gets a source wrong: a link it made up, and a real link to
// a different article.
func ProbeArticle(ctx context.Context, link, title string) error {
	if err := CheckSSRF(link); err != nil {
		return fmt.Errorf("link refused: %v", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return fmt.Errorf("not a usable link: %v", err)
	}
	req.Header.Set("User-Agent", fetchUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	redirects := 0
	client := &http.Client{
		CheckRedirect: func(r *http.Request, _ []*http.Request) error {
			redirects++
			if redirects > 5 {
				return errors.New("too many redirects")
			}
			return CheckSSRF(r.URL.String())
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("the link did not open: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the link answered HTTP %d; use the article's own working link", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("the page could not be read: %v", err)
	}
	page := " " + foldWords(string(body)) + " "
	words := strings.Fields(foldWords(title))
	if len(words) == 0 {
		return errors.New("empty title")
	}
	found := 0
	for _, w := range words {
		if strings.Contains(page, " "+w+" ") {
			found++
		}
	}
	if found*10 < len(words)*7 {
		return fmt.Errorf("the page at this link does not carry the title (%d of %d words found); file the article from the page you actually opened", found, len(words))
	}
	return nil
}

// foldWords is lower case, no Vietnamese accents, words split on anything
// that is not a letter or digit. HTML tags only add words.
func foldWords(s string) string { return kienthuc.Fold(html.UnescapeString(s)) }
