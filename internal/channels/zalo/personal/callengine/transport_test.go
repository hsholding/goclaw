package callengine

import (
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestTransportEncryptGolden: AES-128-CBC + hex + `$` + 4000-character
// chunking produce exactly the frames of the JS transport, for the default
// key and for short / long custom keys, and decrypt back to the same JSON.
func TestTransportEncryptGolden(t *testing.T) {
	g := loadGolden(t, "transport_golden.json")
	if DefaultZaloCallIpcKeyBase64 != gStr(g, "defaultKeyBase64") {
		t.Errorf("default key %q, want %q", DefaultZaloCallIpcKeyBase64, gStr(g, "defaultKeyBase64"))
	}
	multiChunk, exactBoundary := 0, 0
	for i, c := range gArr(t, g, "cases") {
		tr := NewZaloCallTransport(ZaloCallTransportOptions{SocketID: "golden", KeyBase64: gStr(c, "keyBase64")})
		plain := gStr(c, "plain")
		var want []string
		for _, f := range gArr(t, c, "frames") {
			want = append(want, f.(string))
		}
		if len(want) > 1 {
			multiChunk++
		}
		if len(want[len(want)-1]) == maxIpcChunkLength+1 {
			exactBoundary++
		}

		got, err := tr.EncryptFrames(plain)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("case %d (%d plaintext bytes): frames differ\n got %d frames %.80s\nwant %d frames %.80s", i, len(plain), len(got), got[0], len(want), want[0])
			continue
		}
		// An object payload goes through Stringify, which must reproduce
		// JSON.stringify byte for byte.
		if !gBool(c, "payloadIsString") {
			obj, err := ParseJSONObject([]byte(plain))
			if err != nil {
				t.Fatalf("case %d: %v", i, err)
			}
			fromObj, err := tr.EncryptFrames(obj)
			if err != nil || strings.Join(fromObj, "|") != strings.Join(want, "|") {
				t.Errorf("case %d: frames of the object payload differ (Stringify = %.120s)", i, Stringify(obj))
			}
		}

		msg, err := tr.DecryptFrame(strings.Join(want, ""))
		if wantJSON, ok := jsGet(c, "decryptedJson").(string); ok {
			if err != nil {
				t.Errorf("case %d: decrypt: %v", i, err)
			} else if msg.String() != wantJSON {
				t.Errorf("case %d: decrypted %.120s, want %.120s", i, msg.String(), wantJSON)
			}
			// Also without the trailing `$`.
			if again, err := tr.DecryptFrame(strings.TrimSuffix(strings.Join(want, ""), "$")); err != nil || again.String() != wantJSON {
				t.Errorf("case %d: decrypt without $: %v", i, err)
			}
		} else if err == nil {
			t.Errorf("case %d: JS failed to decrypt (%s) but Go returned %s", i, gStr(c, "decryptError"), msg)
		}
	}
	if multiChunk == 0 || exactBoundary == 0 {
		t.Errorf("golden cases: %d multi-chunk, %d ending exactly on a chunk boundary", multiChunk, exactBoundary)
	}

	if runtime.GOOS != "windows" {
		tr := NewZaloCallTransport(ZaloCallTransportOptions{SocketID: gStr(g, "socketId")})
		if tr.ReceiveSocketPath != gStr(g, "receiveSocketPath") || tr.SendSocketPath != gStr(g, "sendSocketPath") {
			t.Errorf("socket paths %s %s", tr.ReceiveSocketPath, tr.SendSocketPath)
		}
	}
}

func TestTransportDefaults(t *testing.T) {
	tr := NewZaloCallTransport(ZaloCallTransportOptions{})
	if !regexp.MustCompile(`^\d+_\d+$`).MatchString(tr.SocketID) {
		t.Errorf("default socket id %q", tr.SocketID)
	}
	if tr.KeyBase64 != DefaultZaloCallIpcKeyBase64 || tr.ackTimeout != 250*time.Millisecond {
		t.Errorf("defaults: key %q ack %v", tr.KeyBase64, tr.ackTimeout)
	}
	if tr.IsConnected() {
		t.Error("connected before Start")
	}
	if _, err := tr.DecryptFrame("zz"); err == nil || !strings.HasPrefix(err.Error(), "zalo call:") {
		t.Errorf("bad hex: %v", err)
	}
	if _, err := tr.DecryptFrame("00112233445566778899aabbccddeeff"); err == nil {
		t.Error("garbage block decrypted")
	}
	if _, err := tr.DecryptFrame(""); err == nil {
		t.Error("empty frame decrypted")
	}
}

// --- behaviour tests with an in-process fake peer (the `ZaloCall` side).

type transportEvents struct {
	ready, connected, rawAck, closed atomic.Int32
	messages                         chan *JSONObject
	errors                           chan error
}

func newTransportEvents() *transportEvents {
	return &transportEvents{messages: make(chan *JSONObject, 64), errors: make(chan error, 64)}
}

func (e *transportEvents) handlers() ZaloCallTransportEvents {
	return ZaloCallTransportEvents{
		OnReady:           func() { e.ready.Add(1) },
		OnClientConnected: func() { e.connected.Add(1) },
		OnRawAck:          func() { e.rawAck.Add(1) },
		OnClose:           func() { e.closed.Add(1) },
		OnMessage:         func(m *JSONObject) { e.messages <- m },
		OnError:           func(err error) { e.errors <- err },
	}
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	// Unix socket paths are limited to ~104 bytes; t.TempDir() can be longer.
	dir, err := os.MkdirTemp("/tmp", "zc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func startTestTransport(t *testing.T, opts ZaloCallTransportOptions) (*ZaloCallTransport, *transportEvents) {
	t.Helper()
	dir := shortSocketDir(t)
	opts.ReceiveSocketPath = filepath.Join(dir, "r")
	opts.SendSocketPath = filepath.Join(dir, "s")
	tr := NewZaloCallTransport(opts)
	ev := newTransportEvents()
	tr.SetEvents(ev.handlers())
	if err := tr.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tr.Close()
		waitDone(t, "transport goroutines", tr.Wait)
	})
	return tr, ev
}

func waitDone(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("timeout waiting for %s", what)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fakePeer plays the `ZaloCall` process: a client of both sockets.
type fakePeer struct {
	t        *testing.T
	tr       *ZaloCallTransport // only for its key (EncryptFrames / DecryptFrame)
	send     net.Conn           // the transport's send socket: we read frames and write "ack"
	receive  net.Conn           // the transport's receive socket: we write frames
	leftover []byte
}

func dialPeer(t *testing.T, tr *ZaloCallTransport) *fakePeer {
	t.Helper()
	p := &fakePeer{t: t, tr: tr}
	var err error
	if p.send, err = net.Dial("unix", tr.SendSocketPath); err != nil {
		t.Fatal(err)
	}
	if p.receive, err = net.Dial("unix", tr.ReceiveSocketPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.send.Close(); p.receive.Close() })
	return p
}

// readChunk reads one chunk from the send socket: 4000 characters, or fewer
// ending with `$`. ok is false when nothing complete arrived within timeout.
func (p *fakePeer) readChunk(timeout time.Duration) (chunk string, ok bool) {
	p.t.Helper()
	deadline := time.Now().Add(timeout)
	buf := make([]byte, 8192)
	for {
		if i := strings.IndexByte(string(p.leftover), '$'); i >= 0 && i <= maxIpcChunkLength {
			chunk, p.leftover = string(p.leftover[:i+1]), p.leftover[i+1:]
			return chunk, true
		}
		if len(p.leftover) >= maxIpcChunkLength {
			chunk, p.leftover = string(p.leftover[:maxIpcChunkLength]), p.leftover[maxIpcChunkLength:]
			return chunk, true
		}
		p.send.SetReadDeadline(deadline)
		n, err := p.send.Read(buf)
		p.leftover = append(p.leftover, buf[:n]...)
		if err != nil {
			if len(p.leftover) == 0 {
				return "", false
			}
			if ne, isNet := err.(net.Error); !isNet || !ne.Timeout() {
				p.t.Fatalf("peer read: %v", err)
			}
			return "", false
		}
	}
}

func (p *fakePeer) ack() {
	p.t.Helper()
	if _, err := p.send.Write([]byte("ack")); err != nil {
		p.t.Fatalf("peer ack: %v", err)
	}
}

// readMessage reads and acknowledges chunks until a message is complete.
func (p *fakePeer) readMessage() *JSONObject {
	p.t.Helper()
	var hexText strings.Builder
	for {
		chunk, ok := p.readChunk(5 * time.Second)
		if !ok {
			p.t.Fatal("peer: no chunk within 5s")
		}
		p.ack()
		hexText.WriteString(chunk)
		if strings.HasSuffix(chunk, "$") {
			break
		}
	}
	msg, err := p.tr.DecryptFrame(hexText.String())
	if err != nil {
		p.t.Fatalf("peer decrypt: %v", err)
	}
	return msg
}

// writeMessage sends one encrypted message to the transport.
func (p *fakePeer) writeMessage(payload any) {
	p.t.Helper()
	frames, err := p.tr.EncryptFrames(payload)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := p.receive.Write([]byte(strings.Join(frames, ""))); err != nil {
		p.t.Fatalf("peer write: %v", err)
	}
}

func recvMessage(t *testing.T, ch <-chan *JSONObject) *JSONObject {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for a message event")
		return nil
	}
}

func recvError(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for an error event")
		return nil
	}
}

func assertNoError(t *testing.T, ch <-chan error) {
	t.Helper()
	select {
	case err := <-ch:
		t.Errorf("unexpected error event: %v", err)
	default:
	}
}

func TestTransportStartConnectSendReceive(t *testing.T) {
	tr, ev := startTestTransport(t, ZaloCallTransportOptions{})
	if ev.ready.Load() != 1 {
		t.Fatalf("ready fired %d times", ev.ready.Load())
	}
	for _, path := range []string{tr.SendSocketPath, tr.ReceiveSocketPath} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("socket %s: %v", path, err)
		}
		if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0o600 {
			t.Errorf("socket %s has mode %v, want a 0600 socket", path, fi.Mode())
		}
	}
	if err := tr.Start(); err == nil {
		t.Error("second Start succeeded")
	}

	// Half-connected is not connected.
	sendOnly, err := net.Dial("unix", tr.SendSocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer sendOnly.Close()
	time.Sleep(20 * time.Millisecond)
	if tr.IsConnected() || ev.connected.Load() != 0 {
		t.Fatal("connected with only the send socket")
	}

	peer := dialPeer(t, tr)
	eventually(t, "client_connected", func() bool { return ev.connected.Load() == 1 && tr.IsConnected() })

	// transport -> peer
	if err := tr.Send(NewJSONObject("type", "update", "command", "init", "data", NewJSONObject("n", 1))); err != nil {
		t.Fatal(err)
	}
	if got := peer.readMessage().String(); got != `{"type":"update","command":"init","data":{"n":1}}` {
		t.Errorf("peer received %s", got)
	}
	eventually(t, "raw_ack", func() bool { return ev.rawAck.Load() == 1 })

	// peer -> transport: one frame split over two writes, then two frames in one write.
	frames, _ := tr.EncryptFrames(`{"type":"ready"}`)
	frame := frames[0]
	peer.receive.Write([]byte(frame[:10]))
	time.Sleep(10 * time.Millisecond)
	peer.receive.Write([]byte(frame[10:]))
	if got := recvMessage(t, ev.messages).String(); got != `{"type":"ready"}` {
		t.Errorf("message 1: %s", got)
	}
	a, _ := tr.EncryptFrames(`{"type":"a","n":1}`)
	b, _ := tr.EncryptFrames(`{"type":"b","n":2}`)
	peer.receive.Write([]byte(a[0] + "$$" + b[0])) // empty frames between `$` are skipped
	if got := recvMessage(t, ev.messages).GetString("type"); got != "a" {
		t.Errorf("message 2: %s", got)
	}
	if got := recvMessage(t, ev.messages).GetString("type"); got != "b" {
		t.Errorf("message 3: %s", got)
	}
	// A message larger than one chunk arrives as one message.
	big := NewJSONObject("type", "big", "data", strings.Repeat("y", 9000))
	peer.writeMessage(big)
	if got := recvMessage(t, ev.messages); got.String() != big.String() {
		t.Errorf("big message: %d bytes", len(got.String()))
	}
	// client_connected fires once, even if the peer reconnects.
	again := dialPeer(t, tr)
	_ = again
	time.Sleep(20 * time.Millisecond)
	if ev.connected.Load() != 1 {
		t.Errorf("client_connected fired %d times", ev.connected.Load())
	}
	assertNoError(t, ev.errors)
}

func TestTransportChunkedSendWaitsForAck(t *testing.T) {
	tr, _ := startTestTransport(t, ZaloCallTransportOptions{AckTimeoutMs: 60_000})
	peer := dialPeer(t, tr)
	msg := NewJSONObject("type", "big", "data", strings.Repeat("x", 5000)) // 3 chunks
	want, _ := tr.EncryptFrames(msg)
	if len(want) != 3 {
		t.Fatalf("expected 3 chunks, got %d", len(want))
	}
	if err := tr.Send(msg); err != nil {
		t.Fatal(err)
	}
	if err := tr.Send(NewJSONObject("type", "second")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		chunk, ok := peer.readChunk(5 * time.Second)
		if !ok || chunk != want[i] {
			t.Fatalf("chunk %d: ok=%v len=%d, want len %d", i, ok, len(chunk), len(want[i]))
		}
		// Nothing else is written until this chunk is acknowledged.
		if extra, ok := peer.readChunk(60 * time.Millisecond); ok {
			t.Fatalf("chunk %d: next chunk (%d bytes) sent before the ack", i, len(extra))
		}
		peer.ack()
	}
	if got := peer.readMessage().GetString("type"); got != "second" {
		t.Errorf("second message: %s", got)
	}
}

func TestTransportAckTimeout(t *testing.T) {
	tr, ev := startTestTransport(t, ZaloCallTransportOptions{AckTimeoutMs: 80})
	peer := dialPeer(t, tr)
	tr.Send(NewJSONObject("type", "one"))
	tr.Send(NewJSONObject("type", "two"))
	if _, ok := peer.readChunk(5 * time.Second); !ok {
		t.Fatal("first frame not sent")
	}
	start := time.Now()
	// No ack: the second frame is held back for the ack timeout, then sent.
	if _, ok := peer.readChunk(30 * time.Millisecond); ok {
		t.Fatal("second frame sent before the ack timeout")
	}
	chunk, ok := peer.readChunk(5 * time.Second)
	if !ok {
		t.Fatal("second frame never sent")
	}
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Errorf("second frame after %v, want >= ack timeout", elapsed)
	}
	if msg, err := tr.DecryptFrame(chunk); err != nil || msg.GetString("type") != "two" {
		t.Errorf("second frame: %v %v", msg, err)
	}
	if ev.rawAck.Load() != 0 {
		t.Error("raw_ack without an ack")
	}
}

func TestTransportQueuesUntilPeerConnects(t *testing.T) {
	tr, _ := startTestTransport(t, ZaloCallTransportOptions{})
	tr.Send(NewJSONObject("type", "early", "n", 1))
	tr.Send(NewJSONObject("type", "early", "n", 2))
	time.Sleep(20 * time.Millisecond)
	peer := dialPeer(t, tr)
	for n := 1; n <= 2; n++ {
		if got := peer.readMessage(); gInt(got, "n") != n {
			t.Errorf("queued message %d: %s", n, got)
		}
	}
}

func TestTransportReceiveErrors(t *testing.T) {
	tr, ev := startTestTransport(t, ZaloCallTransportOptions{})
	peer := dialPeer(t, tr)

	peer.receive.Write([]byte("nothex$"))
	if err := recvError(t, ev.errors); !strings.HasPrefix(err.Error(), "zalo call:") {
		t.Errorf("bad hex error: %v", err)
	}
	peer.receive.Write([]byte("00112233445566778899aabbccddeeff$"))
	recvError(t, ev.errors) // bad decrypt
	peer.writeMessage(`[1,2,3]`)
	recvError(t, ev.errors) // not an object
	peer.writeMessage(`not json`)
	recvError(t, ev.errors)

	// The stream stays usable after bad frames.
	peer.writeMessage(NewJSONObject("type", "ok"))
	if got := recvMessage(t, ev.messages).GetString("type"); got != "ok" {
		t.Errorf("after errors: %s", got)
	}

	// More than 4 MB without a `$` resets the buffer with an error.
	junk := []byte(strings.Repeat("ab", 512*1024)) // 1 MB
	go func() {
		for i := 0; i < 5; i++ {
			if _, err := peer.receive.Write(junk); err != nil {
				return
			}
		}
	}()
	if err := recvError(t, ev.errors); !strings.Contains(err.Error(), "exceeded maximum allowed size") {
		t.Errorf("overflow error: %v", err)
	}
	if got := len(ev.messages); got != 0 {
		t.Errorf("%d unexpected messages", got)
	}
}

func TestTransportCloseAndRestart(t *testing.T) {
	base := runtime.NumGoroutine()
	dir := shortSocketDir(t)
	// A stale file at the socket path is removed by Start.
	if err := os.WriteFile(filepath.Join(dir, "r"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := NewZaloCallTransport(ZaloCallTransportOptions{
		ReceiveSocketPath: filepath.Join(dir, "r"), SendSocketPath: filepath.Join(dir, "s"), AckTimeoutMs: 20,
	})
	ev := newTransportEvents()
	tr.SetEvents(ev.handlers())

	for round := 1; round <= 2; round++ {
		if err := tr.Start(); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		peer := dialPeer(t, tr)
		eventually(t, "client_connected", func() bool { return int(ev.connected.Load()) == round })
		tr.Send(NewJSONObject("type", "hello", "round", round))
		if got := peer.readMessage(); gInt(got, "round") != round {
			t.Errorf("round %d: got %s", round, got)
		}
		// Leave frames queued and an ack timer pending when closing.
		tr.Send(NewJSONObject("type", "pending", "data", strings.Repeat("z", 9000)))

		if err := tr.Close(); err != nil {
			t.Fatal(err)
		}
		waitDone(t, "transport goroutines", tr.Wait)
		if int(ev.closed.Load()) != round || tr.IsConnected() {
			t.Errorf("round %d: closed=%d connected=%v", round, ev.closed.Load(), tr.IsConnected())
		}
		for _, path := range []string{tr.SendSocketPath, tr.ReceiveSocketPath} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("round %d: %s still exists (%v)", round, path, err)
			}
		}
		// The peer sees both connections closed.
		peer.receive.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := peer.receive.Read(make([]byte, 1)); err == nil {
			t.Error("receive connection still open after Close")
		}
		tr.mu.Lock()
		queued, timer := len(tr.outgoingQueue), tr.ackTimer
		tr.mu.Unlock()
		if queued != 0 || timer != nil {
			t.Errorf("round %d: %d frames queued, timer %v after Close", round, queued, timer)
		}
		peer.send.Close()
		peer.receive.Close()
	}
	// Close is idempotent and safe before Start.
	if err := tr.Close(); err != nil {
		t.Fatal(err)
	}
	if err := NewZaloCallTransport(ZaloCallTransportOptions{SocketID: "never-started-" + filepath.Base(dir)}).Close(); err != nil {
		t.Fatal(err)
	}
	assertNoError(t, ev.errors)

	// No goroutine survives.
	eventually(t, "goroutines to exit", func() bool { return runtime.NumGoroutine() <= base })
}

func TestTransportCloseFromCallback(t *testing.T) {
	tr, _ := startTestTransport(t, ZaloCallTransportOptions{})
	var once sync.Once
	closed := make(chan struct{})
	tr.SetEvents(ZaloCallTransportEvents{
		OnMessage: func(*JSONObject) {
			once.Do(func() {
				tr.Close() // must not deadlock on the reader goroutine
				close(closed)
			})
		},
	})
	peer := dialPeer(t, tr)
	peer.writeMessage(NewJSONObject("type", "bye"))
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close from a callback deadlocked")
	}
	waitDone(t, "transport goroutines", tr.Wait)
}

func TestTransportPeerDisconnect(t *testing.T) {
	tr, ev := startTestTransport(t, ZaloCallTransportOptions{AckTimeoutMs: 10})
	peer := dialPeer(t, tr)
	eventually(t, "connected", tr.IsConnected)
	peer.send.Close()
	peer.receive.Close()
	eventually(t, "disconnected", func() bool { return !tr.IsConnected() })
	// Sending while disconnected only queues.
	if err := tr.Send(NewJSONObject("type", "later")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	assertNoError(t, ev.errors) // a clean EOF is not an error
	// A new peer gets the queued message.
	peer2 := dialPeer(t, tr)
	if got := peer2.readMessage().GetString("type"); got != "later" {
		t.Errorf("after reconnect: %s", got)
	}
}

func TestTransportStartError(t *testing.T) {
	tr := NewZaloCallTransport(ZaloCallTransportOptions{
		ReceiveSocketPath: "/nonexistent-dir-zc/r", SendSocketPath: "/nonexistent-dir-zc/s",
	})
	err := tr.Start()
	if err == nil || !strings.HasPrefix(err.Error(), "zalo call:") {
		t.Fatalf("Start in a missing directory: %v", err)
	}
	// A failed Start leaves nothing behind and can be retried.
	dir := shortSocketDir(t)
	tr2 := NewZaloCallTransport(ZaloCallTransportOptions{ReceiveSocketPath: filepath.Join(dir, "r"), SendSocketPath: "/nonexistent-dir-zc/s"})
	if err := tr2.Start(); err == nil {
		t.Fatal("Start with a bad send path succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, "r")); !os.IsNotExist(err) {
		t.Errorf("receive socket left behind: %v", err)
	}
	waitDone(t, "no goroutines", tr2.Wait)
}
