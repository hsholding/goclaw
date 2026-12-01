package store

import (
	"context"
	"sync/atomic"
	"testing"
)

func TestRunsWithoutALocaleUseTheConfiguredDefault(t *testing.T) {
	defaultLocale = atomic.Value{}
	if got := LocaleFromContext(context.Background()); got != "en" {
		t.Fatalf("unset default = %q, want en", got)
	}
	SetDefaultLocale(" vi ")
	if got := LocaleFromContext(context.Background()); got != "vi" {
		t.Fatalf("channel run locale = %q, want vi", got)
	}
	if got := LocaleFromContext(WithLocale(context.Background(), "zh")); got != "zh" {
		t.Fatalf("an explicit locale must win, got %q", got)
	}
	SetDefaultLocale("")
	if DefaultLocale() != "vi" {
		t.Fatal("an empty value must not clear the default")
	}
	defaultLocale = atomic.Value{}
}
