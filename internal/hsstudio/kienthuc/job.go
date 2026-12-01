package kienthuc

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/i18n"
)

// Run sends the morning draft to the owner, once a day.
func (d *Doc) Run(ctx context.Context) {
	if d.KV == nil || d.Send == nil || d.Owner == "" {
		slog.Info("kienthuc: no owner or no way to message him; the morning draft is off")
		return
	}
	if err := d.Load(ctx); err != nil {
		slog.Warn("kienthuc: cannot read the stored document", "error", err)
	}
	slog.Info("kienthuc: morning draft started", "at", clock(d.DraftAt), "until", clock(d.DraftUntil), "owner", d.Owner)
	t := time.NewTicker(d.Tick)
	defer t.Stop()
	for {
		d.Morning(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// Morning builds today's draft and sends it to the owner, once, between
// DraftAt and DraftUntil. A send that fails is tried again on the next tick
// with the same draft; a day with nothing new sends nothing.
func (d *Doc) Morning(ctx context.Context) {
	now := d.clock()
	minute := now.Hour()*60 + now.Minute()
	if minute < d.DraftAt || minute > d.DraftUntil {
		return
	}
	today := now.Format(time.DateOnly)

	d.mu.Lock()
	st, err := d.load(ctx)
	if err != nil {
		d.mu.Unlock()
		slog.Warn("kienthuc: cannot read the stored document", "error", err)
		return
	}
	if st.Ran == today {
		d.mu.Unlock()
		return
	}
	dr := st.Draft
	if dr == nil || dr.Date != today || dr.SentAt != nil {
		dr, err = d.build(ctx, st, true)
		if err != nil {
			st.Ran = today // an empty base will not fill itself by the next minute
			_ = d.save(ctx, st)
			d.mu.Unlock()
			slog.Warn("kienthuc: no draft today", "error", err)
			return
		}
		if dr.Empty {
			st.Ran = today
			_ = d.save(ctx, st)
			d.mu.Unlock()
			slog.Info("kienthuc: nothing new today; no draft sent")
			return
		}
		st.Draft = dr
		if err := d.save(ctx, st); err != nil {
			d.mu.Unlock()
			slog.Warn("kienthuc: cannot save the draft", "error", err)
			return
		}
	}
	text := DraftText(d.Locale, dr, st.Approved)
	d.mu.Unlock()

	if err := d.Send(ctx, d.Owner, text); err != nil {
		slog.Warn("kienthuc: could not send the draft; trying again", "owner", d.Owner, "error", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	st, err = d.load(ctx)
	if err != nil {
		return
	}
	st.Ran = today
	if st.Draft != nil && st.Draft.Date == today {
		sent := d.clock()
		st.Draft.SentAt = &sent
	}
	if err := d.save(ctx, st); err != nil {
		slog.Warn("kienthuc: cannot mark the draft sent", "error", err)
	}
	slog.Info("kienthuc: draft sent", "owner", d.Owner, "news", len(dr.News), "changed", strings.Join(dr.Changed, ","))
}

// DraftText is the message asking the owner to approve a draft. The tool
// uses it too, so an asked-for rebuild reads the same as the morning one.
func DraftText(locale string, dr *Draft, approved *Version) string {
	var b strings.Builder
	day := dr.Date
	if t, err := time.Parse(time.DateOnly, dr.Date); err == nil {
		day = t.Format("02/01")
	}
	b.WriteString(i18n.T(locale, i18n.MsgKTDraftHead, day))
	b.WriteString("\n\n")
	if approved == nil {
		b.WriteString(i18n.T(locale, i18n.MsgKTDraftFirst))
		b.WriteString("\n")
	} else {
		b.WriteString(i18n.T(locale, i18n.MsgKTDraftSince, approved.No))
		b.WriteString("\n")
		for _, l := range append(append([]string{}, dr.CartLines...), dr.BaseLines...) {
			if strings.HasPrefix(l, "Số liệu chuẩn mới:") || strings.HasPrefix(l, "Bỏ khỏi số liệu chuẩn:") {
				continue // spelled out below
			}
			b.WriteString("• " + l + "\n")
		}
	}
	if len(dr.News) > 0 {
		b.WriteString("\n" + i18n.T(locale, i18n.MsgKTDraftNewsHead, len(dr.News)) + "\n")
		for i, n := range dr.News {
			fmt.Fprintf(&b, "%d. %s (%s) %s\n", i+1, strings.TrimRight(n.Title, ". "), n.Source, n.URL)
		}
	}
	if approved != nil && (len(dr.Added) > 0 || len(dr.Removed) > 0) {
		b.WriteString("\n" + i18n.T(locale, i18n.MsgKTDraftFigures) + "\n")
		for _, l := range dr.Added {
			b.WriteString("+ " + strings.TrimLeft(l, "-*• ") + "\n")
		}
		for _, l := range dr.Removed {
			b.WriteString("− " + strings.TrimLeft(l, "-*• ") + "\n")
		}
	}
	if len(dr.Warnings) > 0 {
		b.WriteString("\n" + i18n.T(locale, i18n.MsgKTWarnHead) + "\n")
		for _, w := range dr.Warnings {
			b.WriteString("• " + warningText(locale, w, approved) + "\n")
		}
	}
	b.WriteString("\n" + i18n.T(locale, i18n.MsgKTDraftTail))
	return b.String()
}

func warningText(locale, w string, approved *Version) string {
	parts := strings.SplitN(w, "|", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	switch parts[0] {
	case WarnPhone:
		return i18n.T(locale, i18n.MsgKTWarnPhone, parts[1])
	case WarnEmail:
		return i18n.T(locale, i18n.MsgKTWarnEmail, parts[1])
	case WarnBanned:
		return i18n.T(locale, i18n.MsgKTWarnBanned, parts[2], parts[1])
	case WarnCart:
		if approved == nil {
			return i18n.T(locale, i18n.MsgKTWarnCartNone)
		}
		return i18n.T(locale, i18n.MsgKTWarnCart, approved.No)
	}
	return w
}
