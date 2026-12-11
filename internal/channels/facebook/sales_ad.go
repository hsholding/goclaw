package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/nextlevelbuilder/goclaw/internal/fbsales"
)

// GetAdInfo reads what the team needs to know about an ad a customer
// clicked: its name in Ads Manager, its ad set and campaign, and a link to
// the post. The page token reads the ads that promote its own page. A
// missing link is not an error.
func (g *GraphClient) GetAdInfo(ctx context.Context, adID string) (fbsales.AdInfo, error) {
	if err := validateFBID(adID); err != nil {
		return fbsales.AdInfo{}, err
	}
	fields := url.QueryEscape("name,adset{name},campaign{name},creative{effective_object_story_id,object_type}")
	data, err := g.doRequest(ctx, http.MethodGet, "/"+adID+"?fields="+fields, nil)
	if err != nil {
		return fbsales.AdInfo{}, err
	}
	var out struct {
		Name  string `json:"name"`
		AdSet struct {
			Name string `json:"name"`
		} `json:"adset"`
		Campaign struct {
			Name string `json:"name"`
		} `json:"campaign"`
		Creative struct {
			Story string `json:"effective_object_story_id"`
			Type  string `json:"object_type"`
		} `json:"creative"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return fbsales.AdInfo{}, err
	}
	info := fbsales.AdInfo{Name: out.Name, AdSet: out.AdSet.Name, Campaign: out.Campaign.Name, Video: out.Creative.Type == "VIDEO"}
	if validateFBID(out.Creative.Story) == nil {
		if data, err := g.doRequest(ctx, http.MethodGet, "/"+out.Creative.Story+"?fields=permalink_url", nil); err == nil {
			var p struct {
				Permalink string `json:"permalink_url"`
			}
			if json.Unmarshal(data, &p) == nil {
				info.Link = metaLink(p.Permalink)
			}
		}
	}
	return info, nil
}

var errAdMoved = errors.New("conversation no longer carries this ad")

// adRetry is how long a failed ad lookup waits before Meta is asked again.
const adRetry = 30 * time.Minute

// adLookup is one ad's answer from Meta, kept for the channel's lifetime:
// the page runs a handful of ads, so each is read about once.
type adLookup struct {
	info fbsales.AdInfo
	at   time.Time // when a failed lookup happened; zero on success
}

// adFor names the ad with the given ID, asking Meta only when the channel
// has not learnt it yet (or the last try failed more than adRetry ago). ok
// is false when the name is not known.
func (ch *Channel) adFor(ctx context.Context, adID string, now time.Time) (fbsales.AdInfo, bool) {
	if v, found := ch.ads.Load(adID); found {
		l := v.(adLookup)
		if l.at.IsZero() {
			return l.info, true
		}
		if now.Sub(l.at) < adRetry {
			return fbsales.AdInfo{}, false
		}
	}
	if ch.graphClient == nil {
		return fbsales.AdInfo{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	info, err := ch.graphClient.GetAdInfo(ctx, adID)
	if err != nil || info.Name == "" {
		slog.Warn("facebook sales: ad name not read", "ad_id", adID, "error", err)
		ch.ads.Store(adID, adLookup{at: now})
		return fbsales.AdInfo{}, false
	}
	ch.ads.Store(adID, adLookup{info: info})
	return info, true
}

// fillAd records the clicked ad's name on the conversation when it is not
// there yet, and reports whether c now carries it. c is updated in place.
func (ch *Channel) fillAd(ctx context.Context, sb *SalesBackend, c *fbsales.Conversation, now time.Time) bool {
	if c.AdID == "" {
		return false
	}
	if c.Ad.Name != "" {
		return true
	}
	info, ok := ch.adFor(ctx, c.AdID, now)
	if !ok {
		return false
	}
	c.Ad = info
	if _, err := sb.Store.Update(ctx, ch.pageID, c.PSID, func(s *fbsales.Conversation) error {
		if s.AdID != c.AdID {
			return errAdMoved // gone or changed meanwhile: write nothing
		}
		s.Ad = info
		return nil
	}); err != nil && !errors.Is(err, errAdMoved) {
		slog.Warn("facebook sales: cannot record the ad name", "psid", c.PSID, "error", err)
	}
	return true
}
