package personal

import (
	"context"
	"testing"

	"github.com/nextlevelbuilder/goclaw/internal/bus"
)

func TestOfflineChannelKeepsOutgoingMessagesInMemory(t *testing.T) {
	c := &Channel{}
	c.offline.on = true
	c.offline.outbox = map[string][]string{}

	if err := c.sendOffline(context.Background(), bus.OutboundMessage{ChatID: "111", Content: "xin chào"}); err != nil {
		t.Fatal(err)
	}
	_ = c.sendOffline(context.Background(), bus.OutboundMessage{ChatID: "111", Content: "tin hai"})
	_ = c.sendOffline(context.Background(), bus.OutboundMessage{ChatID: "222", Content: "nhóm"})

	if got := c.EvalDrain("111"); len(got) != 2 || got[0] != "xin chào" {
		t.Fatalf("outbox of 111 = %v", got)
	}
	if got := c.EvalDrain("111"); len(got) != 0 {
		t.Fatalf("drain must clear the chat, got %v", got)
	}
	if got := c.EvalDrain(""); len(got) != 1 || got[0] != "[222] nhóm" {
		t.Fatalf("drain-all = %v", got)
	}
}

func TestEvalInjectIsRefusedOnALiveChannel(t *testing.T) {
	c := &Channel{}
	if err := c.EvalInject("111", "Ai đó", "", "direct", "", "hello"); err == nil {
		t.Fatal("a channel that is not offline must refuse injected messages")
	}
}
