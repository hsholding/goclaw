package facebook

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// LeadgenForwardEnv names where lead-form events are passed on. The page's
// Meta app has one webhook address; when it points here, the CRM that used to
// receive the lead forms gets them from this gateway, byte for byte and with
// Meta's own signature, so its own check still passes.
const LeadgenForwardEnv = "GOCLAW_FB_LEADGEN_FORWARD_URL"

var leadgenClient = &http.Client{Timeout: 20 * time.Second}

func hasLeadgen(p WebhookPayload) bool {
	for _, e := range p.Entry {
		for _, c := range e.Changes {
			if c.Field == "leadgen" {
				return true
			}
		}
	}
	return false
}

// forwardLeadgen passes a verified lead-form delivery on, in the background.
// A failure is logged loudly: a lost lead costs money.
func forwardLeadgen(body []byte, signature string) {
	target := strings.TrimSpace(os.Getenv(LeadgenForwardEnv))
	if target == "" {
		slog.Warn("facebook: a lead-form event arrived but no forward address is set; the CRM will not see it",
			"env", LeadgenForwardEnv)
		return
	}
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" {
		slog.Error("security.facebook.leadgen_forward_unsafe", "reason", "forward address must be https")
		return
	}
	payload := append([]byte(nil), body...)
	go func() {
		for attempt := 1; attempt <= 3; attempt++ {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
			if err != nil {
				cancel()
				slog.Error("facebook: lead-form forward could not be built", "error", err)
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Hub-Signature-256", signature)
			req.Header.Set("User-Agent", "goclaw-fb-forward/1")
			resp, err := leadgenClient.Do(req)
			cancel()
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode < 300 {
					slog.Info("facebook: lead-form event forwarded to the CRM", "status", resp.StatusCode)
					return
				}
				err = &forwardStatus{resp.StatusCode}
			}
			slog.Warn("facebook: lead-form forward failed", "attempt", attempt, "error", err)
			time.Sleep(time.Duration(attempt*attempt) * 2 * time.Second)
		}
		slog.Error("facebook: LEAD LOST — the lead-form event could not be forwarded to the CRM after 3 tries")
	}()
}

type forwardStatus struct{ code int }

func (e *forwardStatus) Error() string { return "HTTP " + http.StatusText(e.code) }
