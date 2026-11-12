package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// APIError is a refused embedding call, carrying the HTTP status so a caller
// can tell a spent quota from a malformed request without reading prose out of
// an error string.
type APIError struct {
	Provider   string
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("embedding API error %d from %s: %s", e.StatusCode, e.Provider, e.Body)
}

// worthAnotherKey reports whether this failure is one a different API key
// might not have.
//
// A spent quota, a rate limit, a revoked key or a billing problem belong to
// the credential, so another credential is worth trying. A 400 or a 404 is the
// request itself — the same request fails the same way everywhere, and trying
// every key in turn would only multiply the error. A server-side fault is
// included because the keys usually sit on different projects, and a transport
// failure is included because nothing came back to judge.
func worthAnotherKey(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		// No HTTP status: a timeout, a DNS failure, a dropped connection.
		return true
	}
	switch apiErr.StatusCode {
	case http.StatusRequestTimeout, // 408
		http.StatusPaymentRequired, // 402 — billing
		http.StatusUnauthorized,    // 401 — key rejected
		http.StatusForbidden,       // 403 — key lacks access
		http.StatusTooManyRequests: // 429 — quota or rate limit
		return true
	}
	return apiErr.StatusCode >= 500
}

// FallbackEmbeddingProvider tries several API keys for the SAME embedding
// model, in order, until one answers.
//
// Why only the same model: an embedding is a position in a space that the
// model defines, so vectors from two models are not comparable. Silently
// falling back to a different model would leave the store holding two
// incompatible sets of coordinates and semantic search quietly returning
// nonsense — which is exactly the failure this gateway has already been
// through once. Candidates reporting a different model are therefore refused
// at construction, loudly, rather than at the first failover.
type FallbackEmbeddingProvider struct {
	providers []EmbeddingProvider

	mu sync.Mutex
	// restAfter[i] is when provider i may be tried again. A provider that has
	// just refused for quota is skipped for a while rather than asked on every
	// single call.
	restAfter []time.Time
}

// restPeriod is how long a refused provider is passed over. Long enough that a
// batch of embeddings does not keep probing a spent key; short enough that an
// hourly rate limit recovers on its own.
const restPeriod = 10 * time.Minute

// NewFallbackEmbeddingProvider chains primary with the backups that serve the
// same model. It returns primary unwrapped when no backup qualifies, so the
// common single-key gateway carries no extra layer.
func NewFallbackEmbeddingProvider(primary EmbeddingProvider, backups ...EmbeddingProvider) EmbeddingProvider {
	if primary == nil {
		return nil
	}
	chain := []EmbeddingProvider{primary}
	for _, b := range backups {
		if b == nil || b.Name() == primary.Name() {
			continue
		}
		if b.Model() != primary.Model() {
			slog.Warn("embedding fallback: ignoring a backup that serves a different model — vectors from two models are not comparable",
				"backup", b.Name(), "backup_model", b.Model(),
				"primary", primary.Name(), "primary_model", primary.Model())
			continue
		}
		chain = append(chain, b)
	}
	if len(chain) == 1 {
		return primary
	}
	names := make([]string, 0, len(chain))
	for _, p := range chain {
		names = append(names, p.Name())
	}
	slog.Info("embedding fallback enabled", "model", primary.Model(), "order", names)
	return &FallbackEmbeddingProvider{
		providers: chain,
		restAfter: make([]time.Time, len(chain)),
	}
}

// Name reports the provider currently expected to serve, so logs and stored
// metadata name something real rather than a wrapper.
func (f *FallbackEmbeddingProvider) Name() string { return f.providers[0].Name() }

// Model is the one model every provider in the chain serves.
func (f *FallbackEmbeddingProvider) Model() string { return f.providers[0].Model() }

// Providers returns the chain in order. It exists for logging and for tests.
func (f *FallbackEmbeddingProvider) Providers() []EmbeddingProvider {
	out := make([]EmbeddingProvider, len(f.providers))
	copy(out, f.providers)
	return out
}

func (f *FallbackEmbeddingProvider) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	now := time.Now()

	// Ready keys first, then the ones resting after an earlier refusal. A rest
	// is a guess about when a quota comes back, not a fact, so a resting key
	// is still asked rather than the call being abandoned.
	ready, resting := f.partition(now)
	order := append(ready, resting...)

	var lastErr error
	for _, i := range order {
		p := f.providers[i]
		vectors, err := p.Embed(ctx, texts)
		if err == nil {
			f.clearRest(i)
			if i > 0 {
				slog.Info("embedding fallback: served by a backup key",
					"provider", p.Name(), "model", p.Model(), "position", i+1)
			}
			return vectors, nil
		}
		lastErr = err

		// The caller going away is not the provider's fault, and neither is a
		// request no key would accept.
		if ctx.Err() != nil {
			return nil, err
		}
		if !worthAnotherKey(err) {
			return nil, err
		}
		f.rest(i, now)
		slog.Warn("embedding provider refused the call; trying the next key",
			"provider", p.Name(), "error", err)
	}

	if lastErr == nil {
		lastErr = errors.New("no provider was available")
	}
	return nil, fmt.Errorf("embedding: every configured key failed: %w", lastErr)
}

// partition splits the chain into the keys ready to try and those resting,
// each keeping the configured order.
func (f *FallbackEmbeddingProvider) partition(now time.Time) (ready, resting []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.providers {
		if now.Before(f.restAfter[i]) {
			resting = append(resting, i)
		} else {
			ready = append(ready, i)
		}
	}
	return ready, resting
}

func (f *FallbackEmbeddingProvider) rest(i int, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restAfter[i] = now.Add(restPeriod)
}

func (f *FallbackEmbeddingProvider) clearRest(i int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restAfter[i] = time.Time{}
}
