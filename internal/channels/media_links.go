package channels

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

// Chat platforms do not keep attachments forever — Zalo deletes them after a
// while — so a file the bot sends today is gone from the conversation later.
// When a long-term link provider is wired in, every outgoing attachment is
// also stored there and its link appended to the message, giving the person a
// copy they can still download months from now.

// MediaLinker turns a local file into a durable public link. It returns
// ("", nil) when the file should not get one.
type MediaLinker func(ctx context.Context, path, filename string) (string, error)

// SetMediaLinker installs the long-term link provider. Passing nil turns the
// feature off; outgoing messages are then sent unchanged.
func (m *Manager) SetMediaLinker(linker MediaLinker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mediaLinker = linker
}

func (m *Manager) mediaLinkerFn() MediaLinker {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mediaLinker
}

// mediaLinkTimeout bounds the upload of one attachment. A slow upload must
// not hold back the message itself for long.
const mediaLinkTimeout = 4 * time.Minute

// attachMediaLinks uploads each attachment and appends its link to the
// message text. The message is returned unchanged when there is no linker, no
// attachment, or every upload fails: a missing link is a smaller problem than
// a message that never arrives, so failures are logged and swallowed.
func (m *Manager) attachMediaLinks(ctx context.Context, msg bus.OutboundMessage) bus.OutboundMessage {
	linker := m.mediaLinkerFn()
	if linker == nil || len(msg.Media) == 0 {
		return msg
	}

	type linked struct {
		name string
		url  string
	}
	var (
		mu    sync.Mutex
		links []linked
		wg    sync.WaitGroup
	)
	for _, media := range msg.Media {
		if media.URL == "" || isRemoteURL(media.URL) {
			continue // already a link, or nothing local to upload
		}
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			upCtx, cancel := context.WithTimeout(ctx, mediaLinkTimeout)
			defer cancel()
			name := filepath.Base(path)
			url, err := linker(upCtx, path, name)
			if err != nil {
				slog.Warn("media link: upload failed, sending without a link",
					"path", path, "channel", msg.Channel, "error", err)
				return
			}
			if url == "" {
				return
			}
			mu.Lock()
			links = append(links, linked{name: name, url: url})
			mu.Unlock()
		}(media.URL)
	}
	wg.Wait()

	if len(links) == 0 {
		return msg
	}
	// Keep the order the attachments were sent in.
	ordered := make([]linked, 0, len(links))
	for _, media := range msg.Media {
		for _, l := range links {
			if l.name == filepath.Base(media.URL) {
				ordered = append(ordered, l)
				break
			}
		}
	}
	if len(ordered) != len(links) {
		ordered = links
	}

	var b strings.Builder
	b.WriteString(strings.TrimRight(msg.Content, "\n"))
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	if len(ordered) == 1 {
		b.WriteString("📎 Link tải lại file: ")
		b.WriteString(ordered[0].url)
	} else {
		b.WriteString("📎 Link tải lại file:")
		for _, l := range ordered {
			b.WriteString("\n• ")
			b.WriteString(l.name)
			b.WriteString(": ")
			b.WriteString(l.url)
		}
	}
	msg.Content = b.String()
	return msg
}

// isRemoteURL reports whether a media reference already points at a server
// rather than a file on disk.
func isRemoteURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}
