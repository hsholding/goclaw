package tools

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// A change that needs a person's agreement cannot take the model's word that
// the agreement was given.
//
// `confirmed=true` is an argument, and the model fills arguments. Text planted
// in a group chat can talk a model into filling it — so a flag alone means the
// "two steps" happen inside one turn, with nobody having been asked. The gate
// makes the second step something only the person can supply:
//
//   - the preview and the confirmation must fall in two different turns, so
//     at least one new message from the verified caller sits between them;
//   - for the changes that create or move an identity, that message must
//     also contain a short code the preview handed out. A model that was
//     steered can call the tool again, but it cannot make the owner type.
//
// Pending changes live in memory. A restart forgets them, and the person is
// simply shown the preview again — forgetting is the safe direction.

// confirmTTL is how long a previewed change may wait for its answer. Long
// enough to read and reply, short enough that an old preview cannot be
// approved by an unrelated message hours later.
const confirmTTL = 10 * time.Minute

type runTurnKey struct{}

type runTurn struct {
	id   string
	text string
}

// WithRunTurn records which turn a tool call belongs to and the text of the
// message that started it. The agent loop sets it once per inbound message.
func WithRunTurn(ctx context.Context, runID, inboundText string) context.Context {
	return context.WithValue(ctx, runTurnKey{}, runTurn{id: runID, text: inboundText})
}

func runTurnFromCtx(ctx context.Context) runTurn {
	t, _ := ctx.Value(runTurnKey{}).(runTurn)
	return t
}

type pendingChange struct {
	code    string
	runID   string
	expires time.Time
	// reserved is something the preview promised that a second preview must
	// not promise again — the directory code a new person was shown with.
	reserved string
}

type confirmGate struct {
	mu      sync.Mutex
	pending map[string]pendingChange
	now     func() time.Time
}

func newConfirmGate() *confirmGate {
	return &confirmGate{pending: map[string]pendingChange{}, now: time.Now}
}

// gateKey scopes a pending change to one caller in one chat. The fingerprint
// is the change itself, so approving one thing can never release another.
func gateKey(ctx context.Context, tool, caller string, fingerprint ...string) string {
	return strings.Join(append([]string{
		tool, caller, ToolChannelFromCtx(ctx), ToolChatIDFromCtx(ctx),
	}, fingerprint...), "\x1f")
}

// propose records a previewed change and returns the code to show, or "" when
// withCode is false.
func (g *confirmGate) propose(ctx context.Context, key string, withCode bool) string {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, p := range g.pending {
		if now.After(p.expires) {
			delete(g.pending, k)
		}
	}
	p := pendingChange{runID: runTurnFromCtx(ctx).id, expires: now.Add(confirmTTL)}
	if prev, ok := g.pending[key]; ok {
		// The same change previewed again keeps its code and what it
		// reserved. A model that repeats a preview must not silently
		// invalidate the code the person is already looking at.
		p.reserved = prev.reserved
		if withCode {
			p.code = prev.code
		}
	}
	if withCode && p.code == "" {
		p.code = newConfirmCode()
	}
	g.pending[key] = p
	return p.code
}

// reserve attaches a value to a pending change, so other previews can avoid
// promising the same thing while this one waits for its answer.
func (g *confirmGate) reserve(key, value string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if p, ok := g.pending[key]; ok {
		p.reserved = value
		g.pending[key] = p
	}
}

// reservation returns what the pending change under key reserved, and what
// every other live pending change reserved.
func (g *confirmGate) reservation(key string) (own string, others []string) {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, p := range g.pending {
		if p.reserved == "" || now.After(p.expires) {
			continue
		}
		if k == key {
			own = p.reserved
		} else {
			others = append(others, p.reserved)
		}
	}
	return own, others
}

// approve reports whether a change may go ahead, and forgets it when it may.
// The error is written for the model: it says what is missing and what to do.
func (g *confirmGate) approve(ctx context.Context, key string) error {
	turn := runTurnFromCtx(ctx)
	g.mu.Lock()
	defer g.mu.Unlock()
	p, ok := g.pending[key]
	if ok && g.now().After(p.expires) {
		delete(g.pending, key)
		ok = false
	}
	switch {
	case !ok:
		return fmt.Errorf("nothing is waiting for confirmation that matches this exactly. " +
			"Call again WITHOUT confirmed to get the preview, show it, and wait for the answer. Nothing was changed.")
	case turn.id == "" || turn.id == p.runID:
		return fmt.Errorf("the confirmation has to come in the person's NEXT message, not in the same turn as the preview. " +
			"Show them the preview and stop. Nothing was changed.")
	case p.code != "" && !containsCode(turn.text, p.code):
		return fmt.Errorf("their message does not contain the confirmation code %s. "+
			"Ask them to reply with that code — a plain \"ok\" is not enough for this change. Nothing was changed.", p.code)
	}
	delete(g.pending, key)
	return nil
}

func newConfirmCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		// No randomness is not a reason to wave a change through; a code
		// derived from the clock is still one the model cannot pre-approve.
		return fmt.Sprintf("%04d", 1000+time.Now().UnixNano()%9000)
	}
	return fmt.Sprintf("%04d", 1000+n.Int64())
}

var digitRuns = regexp.MustCompile(`[0-9]+`)

// containsCode reports whether text carries the code as a number of its own,
// so "1234" is not found inside a phone number.
func containsCode(text, code string) bool {
	return slices.Contains(digitRuns.FindAllString(text, -1), code)
}
