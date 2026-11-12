package callengine

// Port of call-engine/ZaloCallTransport.js (@softtynet/zca-js 2.3.12).
//
// JS name -> Go name
//
//	DEFAULT_ZALOCALL_IPC_KEY_BASE64      -> DefaultZaloCallIpcKeyBase64
//	MAX_IPC_CHUNK_LENGTH (private)       -> maxIpcChunkLength
//	MAX_IPC_RECEIVE_BUFFER_LENGTH (priv) -> maxIpcReceiveBufferLength
//	ZaloCallIpcMessage                   -> *JSONObject ({type, command?, data?, ...})
//	ZaloCallTransportOptions             -> ZaloCallTransportOptions
//	ZaloCallTransportEvents              -> ZaloCallTransportEvents (struct of callbacks)
//	class ZaloCallTransport              -> ZaloCallTransport, NewZaloCallTransport
//	  socketId / sendSocketPath /
//	  receiveSocketPath / keyBase64      -> SocketID / SendSocketPath / ReceiveSocketPath / KeyBase64
//	  encryptFrames                      -> EncryptFrames
//	  decryptFrame                       -> DecryptFrame
//	  start                              -> Start
//	  send                               -> Send
//	  isConnected                        -> IsConnected
//	  close                              -> Close
//	  on(event, fn)                      -> SetEvents (one callback per event)
//
// Events are callbacks, not an EventEmitter: there is one function per event
// and a nil function drops the event. Callbacks run on the transport's
// goroutines (accept / read / timer), one at a time per connection; they must
// not block for long. Close may be called from inside a callback.
//
// Not portable with the standard library: on Windows the JS code listens on
// named pipes (\\.\pipe\...), which Go's net package cannot serve. The pipe
// paths are still computed, but Start returns an error on Windows unless the
// socket paths are overridden with Unix socket paths.

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultZaloCallIpcKeyBase64 is the static AES-128-CBC key of Zalo PC's
// `4KIH` module and of the `ZaloCall` binary.
const DefaultZaloCallIpcKeyBase64 = "yjAF9oqMWl6XfXYJn9mA7w=="

const (
	maxIpcChunkLength         = 4000
	maxIpcReceiveBufferLength = 4 * 1024 * 1024
	defaultIpcAckTimeout      = 250 * time.Millisecond
)

// ZaloCallTransportOptions configure a ZaloCallTransport.
type ZaloCallTransportOptions struct {
	// SocketID is the suffix of the Unix socket / named pipe names. The
	// default "<pid>_<random 0..9999>" isolates this process from a running
	// Zalo PC (which uses the suffix 1111111111).
	SocketID string
	// KeyBase64 is the AES-128-CBC key (default DefaultZaloCallIpcKeyBase64).
	// A decoded key shorter than 16 bytes is zero-padded, a longer one cut.
	KeyBase64 string
	// AckTimeoutMs is how long to wait for the peer's "ack" on one frame
	// before sending the next anyway (default 250; values <= 0 mean default).
	AckTimeoutMs int
	// ReceiveSocketPath / SendSocketPath override the socket paths (Go-only
	// addition, mainly for tests). Defaults: /tmp/zcall_r_<id> and
	// /tmp/zcall_s_<id>.
	ReceiveSocketPath string
	SendSocketPath    string
}

// ZaloCallTransportEvents are the transport's event callbacks (JS event
// names: ready, client_connected, message, raw_ack, error, close).
type ZaloCallTransportEvents struct {
	OnReady           func()                    // both servers are listening
	OnClientConnected func()                    // the peer is connected to both sockets (once per Start)
	OnMessage         func(message *JSONObject) // a decrypted IPC message arrived
	OnRawAck          func()                    // the peer acknowledged a frame
	OnError           func(err error)           // socket error or undecodable frame
	OnClose           func()                    // Close finished
}

// ipcConn is one accepted connection.
type ipcConn struct {
	conn   net.Conn
	closed atomic.Bool // JS socket.destroyed
	done   chan struct{}
	once   sync.Once

	mu    sync.Mutex
	queue [][]byte // pending writes (Node buffers socket.write the same way)
	wake  chan struct{}
}

func newIpcConn(c net.Conn) *ipcConn {
	return &ipcConn{conn: c, done: make(chan struct{}), wake: make(chan struct{}, 1)}
}

func (ic *ipcConn) shutdown() {
	ic.closed.Store(true)
	ic.once.Do(func() { close(ic.done) })
	_ = ic.conn.Close()
}

func (ic *ipcConn) enqueue(b []byte) {
	ic.mu.Lock()
	ic.queue = append(ic.queue, b)
	ic.mu.Unlock()
	select {
	case ic.wake <- struct{}{}:
	default:
	}
}

// ZaloCallTransport is the two-socket IPC transport (ReceiveSocketPath and
// SendSocketPath) used to talk to the `ZaloCall` process, matching Zalo PC's
// `3Zc2` / `4KIH` modules and zrtc_call::ZIpcClientMac (0x10012eb50).
//
// This side is the server of both sockets. Each message is JSON, encrypted
// with AES-128-CBC (zero IV, PKCS#7), hex-encoded, cut into chunks of at most
// 4000 characters, the last chunk ending with `$`. Outgoing chunks go out on
// the send socket one at a time: the next one is written when the peer
// answers "ack" on that socket, or after the ack timeout. Incoming frames
// arrive on the receive socket, delimited by `$`.
//
// The exported fields are read-only.
type ZaloCallTransport struct {
	SocketID          string
	SendSocketPath    string
	ReceiveSocketPath string
	KeyBase64         string

	key        []byte
	iv         []byte
	ackTimeout time.Duration

	mu               sync.Mutex
	events           ZaloCallTransportEvents
	epoch            uint64 // bumped by Close; goroutines of older epochs stay silent
	sendLn           net.Listener
	receiveLn        net.Listener
	sendClient       *ipcConn
	receiveClient    *ipcConn
	conns            map[*ipcConn]struct{}
	receiveBuffer    []byte
	outgoingQueue    []string
	waitingForAck    bool
	ackTimer         *time.Timer
	ackGen           uint64
	emittedConnected bool

	wg sync.WaitGroup
}

// NewZaloCallTransport creates a transport. Nothing is opened until Start.
func NewZaloCallTransport(options ZaloCallTransportOptions) *ZaloCallTransport {
	t := &ZaloCallTransport{
		SocketID:   options.SocketID,
		KeyBase64:  options.KeyBase64,
		ackTimeout: defaultIpcAckTimeout,
		conns:      map[*ipcConn]struct{}{},
	}
	if t.SocketID == "" {
		t.SocketID = fmt.Sprintf("%d_%d", os.Getpid(), rand.IntN(10000))
	}
	if t.KeyBase64 == "" {
		t.KeyBase64 = DefaultZaloCallIpcKeyBase64
	}
	if options.AckTimeoutMs > 0 {
		t.ackTimeout = time.Duration(options.AckTimeoutMs) * time.Millisecond
	}
	decodedKey, _ := decodeBase64Lenient(t.KeyBase64)
	t.key = make([]byte, 16)
	copy(t.key, decodedKey)
	t.iv = make([]byte, 16)
	if runtime.GOOS == "windows" {
		t.ReceiveSocketPath = `\\.\pipe\receive_socket_` + t.SocketID
		t.SendSocketPath = `\\.\pipe\send_socket_` + t.SocketID
	} else {
		t.ReceiveSocketPath = "/tmp/zcall_r_" + t.SocketID
		t.SendSocketPath = "/tmp/zcall_s_" + t.SocketID
	}
	if options.ReceiveSocketPath != "" {
		t.ReceiveSocketPath = options.ReceiveSocketPath
	}
	if options.SendSocketPath != "" {
		t.SendSocketPath = options.SendSocketPath
	}
	return t
}

// SetEvents installs the event callbacks, replacing the previous ones.
func (t *ZaloCallTransport) SetEvents(events ZaloCallTransportEvents) {
	t.mu.Lock()
	t.events = events
	t.mu.Unlock()
}

func (t *ZaloCallTransport) getEvents() ZaloCallTransportEvents {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.events
}

func (t *ZaloCallTransport) emitError(err error) {
	if fn := t.getEvents().OnError; fn != nil {
		fn(err)
	}
}

// EncryptFrames encrypts a message into hex chunks of at most 4000
// characters; the last chunk ends with `$`. A string payload is taken as the
// JSON text itself, anything else goes through Stringify.
func (t *ZaloCallTransport) EncryptFrames(payload any) ([]string, error) {
	var plain []byte
	if s, ok := payload.(string); ok {
		plain = []byte(s)
	} else {
		plain = []byte(Stringify(payload))
	}
	block, err := aes.NewCipher(t.key)
	if err != nil {
		return nil, fmt.Errorf("zalo call: %w", err)
	}
	// PKCS#7 padding.
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := make([]byte, len(plain)+pad)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(pad)
	}
	cipher.NewCBCEncrypter(block, t.iv).CryptBlocks(padded, padded)
	encryptedHex := hex.EncodeToString(padded)

	chunks := []string{}
	for offset := 0; offset < len(encryptedHex); offset += maxIpcChunkLength {
		chunks = append(chunks, encryptedHex[offset:min(offset+maxIpcChunkLength, len(encryptedHex))])
	}
	if len(chunks) == 0 {
		chunks = append(chunks, "$")
	} else {
		chunks[len(chunks)-1] += "$"
	}
	return chunks, nil
}

// DecryptFrame decrypts one complete hex frame (the reassembled chunks, with
// or without the trailing `$`) into the JSON message.
//
// Difference from JS: a frame whose JSON is not an object is an error (JS
// would hand the bare value to the "message" listeners).
func (t *ZaloCallTransport) DecryptFrame(encryptedHex string) (*JSONObject, error) {
	clean := strings.TrimSuffix(encryptedHex, "$")
	raw, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("zalo call: IPC frame is not valid hex: %w", err)
	}
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		return nil, errors.New("zalo call: IPC frame has a wrong final block length")
	}
	block, err := aes.NewCipher(t.key)
	if err != nil {
		return nil, fmt.Errorf("zalo call: %w", err)
	}
	plain := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, t.iv).CryptBlocks(plain, raw)
	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(plain) {
		return nil, errors.New("zalo call: IPC frame bad decrypt")
	}
	for _, b := range plain[len(plain)-pad:] {
		if int(b) != pad {
			return nil, errors.New("zalo call: IPC frame bad decrypt")
		}
	}
	msg, err := ParseJSONObject(plain[:len(plain)-pad])
	if err != nil {
		return nil, fmt.Errorf("zalo call: IPC frame: %w", err)
	}
	return msg, nil
}

// Start opens the two IPC servers (receive and send socket), ready for the
// `ZaloCall` process to connect, and fires OnReady. Stale socket files are
// removed first; the sockets are created with mode 0600.
func (t *ZaloCallTransport) Start() error {
	if runtime.GOOS == "windows" && (strings.HasPrefix(t.ReceiveSocketPath, `\\.\pipe\`) || strings.HasPrefix(t.SendSocketPath, `\\.\pipe\`)) {
		return errors.New("zalo call: IPC transport: Windows named pipes are not supported by the Go standard library")
	}
	t.mu.Lock()
	if t.sendLn != nil || t.receiveLn != nil {
		t.mu.Unlock()
		return errors.New("zalo call: IPC transport already started")
	}
	t.unlinkUnixSockets()
	t.emittedConnected = false
	receiveLn, err := listenUnix(t.ReceiveSocketPath)
	if err != nil {
		t.mu.Unlock()
		return fmt.Errorf("zalo call: IPC listen %s: %w", t.ReceiveSocketPath, err)
	}
	sendLn, err := listenUnix(t.SendSocketPath)
	if err != nil {
		_ = receiveLn.Close()
		t.mu.Unlock()
		return fmt.Errorf("zalo call: IPC listen %s: %w", t.SendSocketPath, err)
	}
	t.receiveLn, t.sendLn = receiveLn, sendLn
	epoch := t.epoch
	t.wg.Add(2)
	t.mu.Unlock()

	go t.acceptLoop(sendLn, epoch, true)
	go t.acceptLoop(receiveLn, epoch, false)

	if fn := t.getEvents().OnReady; fn != nil {
		fn()
	}
	return nil
}

func listenUnix(path string) (net.Listener, error) {
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600) // ignored when unsupported, as in JS
	return ln, nil
}

func (t *ZaloCallTransport) acceptLoop(ln net.Listener, epoch uint64, isSend bool) {
	defer t.wg.Done()
	for {
		c, err := ln.Accept()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) && t.currentEpoch() == epoch {
				t.emitError(fmt.Errorf("zalo call: IPC accept: %w", err))
			}
			return
		}
		ic := newIpcConn(c)
		t.mu.Lock()
		if t.epoch != epoch {
			t.mu.Unlock()
			ic.shutdown()
			return
		}
		t.conns[ic] = struct{}{}
		// Like Node's connection callback, the newest connection replaces the
		// previous client without closing it.
		if isSend {
			t.sendClient = ic
			t.wg.Add(2)
		} else {
			t.receiveClient = ic
			t.wg.Add(1)
		}
		t.mu.Unlock()

		if isSend {
			go t.writeLoop(ic)
		}
		go t.readLoop(ic, isSend)
		t.checkBothConnected()
		if isSend {
			t.mu.Lock()
			t.flushOutgoingQueueLocked()
			t.mu.Unlock()
		}
	}
}

func (t *ZaloCallTransport) currentEpoch() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.epoch
}

func (t *ZaloCallTransport) readLoop(ic *ipcConn, isSend bool) {
	defer t.wg.Done()
	buf := make([]byte, 64*1024)
	for {
		n, err := ic.conn.Read(buf)
		if n > 0 {
			if isSend {
				// The peer answers each chunk with the text "ack".
				if bytes.Contains(buf[:n], []byte("ack")) {
					if fn := t.getEvents().OnRawAck; fn != nil {
						fn()
					}
					t.onAckReceived()
				}
			} else {
				t.handleReceiveChunk(buf[:n])
			}
		}
		if err != nil {
			first := !ic.closed.Swap(true)
			ic.shutdown()
			if first && !errors.Is(err, io.EOF) {
				t.emitError(fmt.Errorf("zalo call: IPC read: %w", err))
			}
			return
		}
	}
}

func (t *ZaloCallTransport) writeLoop(ic *ipcConn) {
	defer t.wg.Done()
	for {
		ic.mu.Lock()
		var frame []byte
		if len(ic.queue) > 0 {
			frame = ic.queue[0]
			ic.queue = ic.queue[1:]
		}
		ic.mu.Unlock()
		if frame == nil {
			select {
			case <-ic.wake:
				continue
			case <-ic.done:
				return
			}
		}
		if _, err := ic.conn.Write(frame); err != nil {
			first := !ic.closed.Swap(true)
			ic.shutdown()
			if first {
				t.emitError(fmt.Errorf("zalo call: IPC write: %w", err))
			}
			return
		}
	}
}

// Send encrypts a message and queues its frames for the `ZaloCall` process;
// they are written one at a time, each waiting for the peer's "ack" (or the
// ack timeout). Messages sent before the peer connects are kept and flushed
// when it does.
func (t *ZaloCallTransport) Send(message any) error {
	frames, err := t.EncryptFrames(message)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.outgoingQueue = append(t.outgoingQueue, frames...)
	t.flushOutgoingQueueLocked()
	t.mu.Unlock()
	return nil
}

// IsConnected reports whether the peer is connected to both sockets.
func (t *ZaloCallTransport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.isConnectedLocked()
}

func (t *ZaloCallTransport) isConnectedLocked() bool {
	return t.sendClient != nil && !t.sendClient.closed.Load() &&
		t.receiveClient != nil && !t.receiveClient.closed.Load()
}

// Close closes every connection and both servers, removes the socket files
// and fires OnClose. Queued frames are dropped. It does not wait for the
// transport's goroutines (so it can be called from a callback); they exit
// right after, see Wait. The transport can be started again afterwards.
func (t *ZaloCallTransport) Close() error {
	t.mu.Lock()
	if t.ackTimer != nil {
		t.ackTimer.Stop()
		t.ackTimer = nil
	}
	t.ackGen++
	t.epoch++
	t.outgoingQueue = nil
	t.waitingForAck = false
	t.emittedConnected = false
	// JS keeps a partial incoming frame across close(); dropping it avoids
	// corrupting the first frame after a restart.
	t.receiveBuffer = nil
	conns := t.conns
	t.conns = map[*ipcConn]struct{}{}
	t.sendClient, t.receiveClient = nil, nil
	sendLn, receiveLn := t.sendLn, t.receiveLn
	t.sendLn, t.receiveLn = nil, nil
	onClose := t.events.OnClose
	t.mu.Unlock()

	for ic := range conns {
		ic.shutdown()
	}
	if sendLn != nil {
		_ = sendLn.Close()
	}
	if receiveLn != nil {
		_ = receiveLn.Close()
	}
	t.unlinkUnixSockets()
	if onClose != nil {
		onClose()
	}
	return nil
}

// Wait blocks until every goroutine started by the transport has exited.
// Call it after Close (not from a transport callback).
func (t *ZaloCallTransport) Wait() { t.wg.Wait() }

func (t *ZaloCallTransport) checkBothConnected() {
	t.mu.Lock()
	fire := t.isConnectedLocked() && !t.emittedConnected
	if fire {
		t.emittedConnected = true
	}
	fn := t.events.OnClientConnected
	t.mu.Unlock()
	if fire && fn != nil {
		fn()
	}
}

func (t *ZaloCallTransport) onAckReceived() {
	t.mu.Lock()
	if t.ackTimer != nil {
		t.ackTimer.Stop()
		t.ackTimer = nil
	}
	t.ackGen++
	t.waitingForAck = false
	t.flushOutgoingQueueLocked()
	t.mu.Unlock()
}

// flushOutgoingQueueLocked writes the next queued frame unless one is still
// waiting for its ack. t.mu must be held.
func (t *ZaloCallTransport) flushOutgoingQueueLocked() {
	if t.waitingForAck || t.sendClient == nil || t.sendClient.closed.Load() {
		return
	}
	if len(t.outgoingQueue) == 0 {
		return
	}
	nextFrame := t.outgoingQueue[0]
	t.outgoingQueue = t.outgoingQueue[1:]
	t.waitingForAck = true
	t.sendClient.enqueue([]byte(nextFrame))
	t.ackGen++
	gen := t.ackGen
	t.ackTimer = time.AfterFunc(t.ackTimeout, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.ackGen != gen {
			return // acked, superseded or closed meanwhile
		}
		t.ackTimer = nil
		t.waitingForAck = false
		t.flushOutgoingQueueLocked()
	})
}

func (t *ZaloCallTransport) handleReceiveChunk(chunk []byte) {
	t.mu.Lock()
	if len(t.receiveBuffer)+len(chunk) > maxIpcReceiveBufferLength {
		t.receiveBuffer = nil
		t.mu.Unlock()
		t.emitError(errors.New("zalo call: IPC receive buffer exceeded maximum allowed size (4MB)"))
		return
	}
	t.receiveBuffer = append(t.receiveBuffer, chunk...)
	var frames []string
	for {
		dollarIdx := bytes.IndexByte(t.receiveBuffer, '$')
		if dollarIdx == -1 {
			break
		}
		if dollarIdx > 0 {
			frames = append(frames, string(t.receiveBuffer[:dollarIdx]))
		}
		t.receiveBuffer = t.receiveBuffer[dollarIdx+1:]
	}
	if len(t.receiveBuffer) == 0 {
		t.receiveBuffer = nil
	}
	events := t.events
	t.mu.Unlock()

	for _, frame := range frames {
		parsed, err := t.DecryptFrame(frame)
		if err != nil {
			if events.OnError != nil {
				events.OnError(err)
			}
			continue
		}
		if events.OnMessage != nil {
			events.OnMessage(parsed)
		}
	}
}

// unlinkUnixSockets removes the socket files (no-op for Windows pipe paths).
func (t *ZaloCallTransport) unlinkUnixSockets() {
	for _, p := range []string{t.SendSocketPath, t.ReceiveSocketPath} {
		if strings.HasPrefix(p, `\\.\pipe\`) {
			continue
		}
		_ = os.Remove(p)
	}
}
