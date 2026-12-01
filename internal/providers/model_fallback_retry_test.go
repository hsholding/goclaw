package providers

import (
	"context"
	"testing"
	"time"
)

// retryingProvider answers through the real RetryDo, the way the HTTP
// providers do, so the tests see how retries and fallback interact.
type retryingProvider struct {
	name  string
	err   error
	calls int
}

func (p *retryingProvider) Chat(ctx context.Context, req ChatRequest) (*ChatResponse, error) {
	cfg := RetryConfig{Attempts: 3, MinDelay: time.Millisecond, MaxDelay: 10 * time.Millisecond}
	return RetryDo(ctx, cfg, func() (*ChatResponse, error) {
		p.calls++
		if p.err != nil {
			return nil, p.err
		}
		return &ChatResponse{Content: req.Model, FinishReason: "stop"}, nil
	})
}

func (p *retryingProvider) ChatStream(ctx context.Context, req ChatRequest, _ func(StreamChunk)) (*ChatResponse, error) {
	return p.Chat(ctx, req)
}

func (p *retryingProvider) DefaultModel() string { return "" }
func (p *retryingProvider) Name() string         { return p.name }

func twoModelChain(primary, backup *retryingProvider, cooldown bool) *ModelFallbackProvider {
	return NewModelFallbackProvider(
		FallbackCandidate{ProviderName: "primary", Provider: primary, Model: "primary-model"},
		[]FallbackCandidate{{ProviderName: "backup", Provider: backup, Model: "backup-model"}},
		0, cooldown)
}

// What 9router sent on 2026-11-25 once Claude's quota ran out on every account.
var lockedModel = &HTTPError{Status: 503, Body: `{"error":{"message":"[antigravity/claude-sonnet-5-5-low] [404] (reset after 1m 55s)"}}`, RetryAfter: 115 * time.Second}

func TestModelFallbackHandsOverOnFirstError(t *testing.T) {
	for name, failure := range map[string]error{
		"locked model, long Retry-After": lockedModel,
		"plain 503":                      &HTTPError{Status: 503, Body: "unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			primary := &retryingProvider{name: "primary", err: failure}
			backup := &retryingProvider{name: "backup"}
			start := time.Now()
			resp, err := twoModelChain(primary, backup, true).ChatStream(context.Background(), ChatRequest{}, func(StreamChunk) {})
			if err != nil || resp.Content != "backup-model" {
				t.Fatalf("got %+v, %v; want the backup's answer", resp, err)
			}
			if primary.calls != 1 {
				t.Errorf("primary called %d times, want 1: a failing model with a backup behind it is not retried", primary.calls)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("hand-over took %v", took)
			}
		})
	}
}

func TestModelFallbackLastCandidateKeepsRetrying(t *testing.T) {
	primary := &retryingProvider{name: "primary", err: &HTTPError{Status: 503, Body: "unavailable"}}
	backup := &retryingProvider{name: "backup", err: &HTTPError{Status: 503, Body: "unavailable"}}
	if _, err := twoModelChain(primary, backup, false).Chat(context.Background(), ChatRequest{}); err == nil {
		t.Fatal("want an error when every model fails")
	}
	if primary.calls != 1 || backup.calls != 3 {
		t.Errorf("calls primary=%d backup=%d, want 1/3: nothing is left after the last model, so it keeps its retries", primary.calls, backup.calls)
	}
}

func TestModelFallbackRetriesWhenTheBackupIsCoolingDown(t *testing.T) {
	primary := &retryingProvider{name: "primary", err: &HTTPError{Status: 503, Body: "unavailable"}}
	backup := &retryingProvider{name: "backup"}
	chain := twoModelChain(primary, backup, true)
	chain.tracker.RecordFailure(CooldownKey("backup", "backup-model"), FailoverRateLimit)

	resp, err := chain.Chat(context.Background(), ChatRequest{})
	if err != nil || resp.Content != "backup-model" {
		t.Fatalf("got %+v, %v; want the backup's probe answer", resp, err)
	}
	if primary.calls != 3 {
		t.Errorf("primary called %d times, want 3: with the backup cooling down the primary keeps its retries", primary.calls)
	}
}
