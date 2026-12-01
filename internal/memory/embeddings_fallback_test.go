package memory

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// stubProvider is an embedding provider whose answers the test dictates.
type stubProvider struct {
	name   string
	model  string
	errs   []error // one per call; a nil entry means success
	calls  int
	vector []float32
}

func (s *stubProvider) Name() string  { return s.name }
func (s *stubProvider) Model() string { return s.model }

func (s *stubProvider) Embed(_ context.Context, texts []string) ([][]float32, error) {
	s.calls++
	if s.calls <= len(s.errs) {
		if err := s.errs[s.calls-1]; err != nil {
			return nil, err
		}
	}
	v := s.vector
	if v == nil {
		v = []float32{1, 0, 0}
	}
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = v
	}
	return out, nil
}

func quotaErr(provider string) error {
	return &APIError{Provider: provider, StatusCode: http.StatusTooManyRequests, Body: "quota exceeded"}
}

func TestTheSecondKeyTakesOverWhenTheFirstIsOutOfQuota(t *testing.T) {
	primary := &stubProvider{name: "gehihi", model: "gemini-embedding-001", errs: []error{quotaErr("gehihi")}}
	backup := &stubProvider{name: "gemini2", model: "gemini-embedding-001", vector: []float32{0, 1, 0}}

	p := NewFallbackEmbeddingProvider(primary, backup)
	got, err := p.Embed(context.Background(), []string{"xin chào"})
	if err != nil {
		t.Fatalf("every key failed: %v", err)
	}
	if len(got) != 1 || got[0][1] != 1 {
		t.Errorf("got %v, want the backup's vector", got)
	}
	if backup.calls != 1 {
		t.Errorf("backup called %d times, want 1", backup.calls)
	}
}

// Vectors from two different models are not comparable, so a backup serving a
// different model must never join the chain.
func TestABackupOnADifferentModelIsRefused(t *testing.T) {
	primary := &stubProvider{name: "gehihi", model: "gemini-embedding-001"}
	wrongModel := &stubProvider{name: "other", model: "text-embedding-3-small"}

	p := NewFallbackEmbeddingProvider(primary, wrongModel)
	if _, ok := p.(*FallbackEmbeddingProvider); ok {
		t.Fatal("a backup on a different model was accepted into the chain")
	}
	if p != EmbeddingProvider(primary) {
		t.Error("want the primary returned unwrapped when no backup qualifies")
	}
}

func TestASingleKeyIsNotWrapped(t *testing.T) {
	primary := &stubProvider{name: "gehihi", model: "gemini-embedding-001"}
	if got := NewFallbackEmbeddingProvider(primary); got != EmbeddingProvider(primary) {
		t.Error("a lone provider should be returned as it is, with no fallback layer")
	}
}

// A request no key would accept must fail once, not once per key.
func TestABadRequestIsNotRetriedOnEveryKey(t *testing.T) {
	badRequest := &APIError{Provider: "gehihi", StatusCode: http.StatusBadRequest, Body: "input too long"}
	primary := &stubProvider{name: "gehihi", model: "m", errs: []error{badRequest}}
	backup := &stubProvider{name: "gemini2", model: "m"}

	p := NewFallbackEmbeddingProvider(primary, backup)
	if _, err := p.Embed(context.Background(), []string{"x"}); err == nil {
		t.Fatal("want the bad request to fail")
	}
	if backup.calls != 0 {
		t.Errorf("backup was called %d times for a request no key would accept", backup.calls)
	}
}

func TestEveryKeyFailingReportsTheLastError(t *testing.T) {
	primary := &stubProvider{name: "a", model: "m", errs: []error{quotaErr("a")}}
	backup := &stubProvider{name: "b", model: "m", errs: []error{quotaErr("b")}}

	p := NewFallbackEmbeddingProvider(primary, backup)
	_, err := p.Embed(context.Background(), []string{"x"})
	if err == nil {
		t.Fatal("want an error when no key works")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Provider != "b" {
		t.Errorf("error = %v, want it to wrap the last key's refusal", err)
	}
}

// Once a key has refused it is passed over on the next call, so a batch does
// not keep probing a spent quota — but it is still the fallback of last
// resort if every other key is also down.
func TestARefusedKeyIsPassedOverNextTime(t *testing.T) {
	primary := &stubProvider{name: "a", model: "m", errs: []error{quotaErr("a")}}
	backup := &stubProvider{name: "b", model: "m"}

	p := NewFallbackEmbeddingProvider(primary, backup)
	ctx := context.Background()
	if _, err := p.Embed(ctx, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Embed(ctx, []string{"y"}); err != nil {
		t.Fatal(err)
	}
	if primary.calls != 1 {
		t.Errorf("the refused key was called %d times, want 1 — it should be resting", primary.calls)
	}
	if backup.calls != 2 {
		t.Errorf("backup called %d times, want 2", backup.calls)
	}
}

func TestACancelledCallDoesNotBurnThroughTheKeys(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	primary := &stubProvider{name: "a", model: "m", errs: []error{context.Canceled}}
	backup := &stubProvider{name: "b", model: "m"}

	p := NewFallbackEmbeddingProvider(primary, backup)
	if _, err := p.Embed(ctx, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the cancellation", err)
	}
	if backup.calls != 0 {
		t.Errorf("backup was called %d times after the caller gave up", backup.calls)
	}
}

func TestWorthAnotherKey(t *testing.T) {
	cases := map[int]bool{
		http.StatusTooManyRequests:     true,
		http.StatusUnauthorized:        true,
		http.StatusForbidden:           true,
		http.StatusPaymentRequired:     true,
		http.StatusRequestTimeout:      true,
		http.StatusInternalServerError: true,
		http.StatusServiceUnavailable:  true,
		http.StatusBadRequest:          false,
		http.StatusNotFound:            false,
		http.StatusConflict:            false,
	}
	for status, want := range cases {
		err := &APIError{Provider: "p", StatusCode: status}
		if got := worthAnotherKey(err); got != want {
			t.Errorf("status %d: worthAnotherKey = %v, want %v", status, got, want)
		}
	}
	// A failure with no HTTP status at all is worth another key: nothing came
	// back to judge.
	if !worthAnotherKey(errors.New("connection reset")) {
		t.Error("a transport failure should be worth trying another key")
	}
}

func TestNameAndModelComeFromThePrimary(t *testing.T) {
	primary := &stubProvider{name: "gehihi", model: "gemini-embedding-001"}
	backup := &stubProvider{name: "gemini2", model: "gemini-embedding-001"}
	p := NewFallbackEmbeddingProvider(primary, backup)

	if p.Name() != "gehihi" {
		t.Errorf("Name() = %q, want the primary's name", p.Name())
	}
	if p.Model() != "gemini-embedding-001" {
		t.Errorf("Model() = %q, want the shared model", p.Model())
	}
}
