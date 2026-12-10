package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"syscall"

	"github.com/coder/websocket"
)

var errExistingServer = errors.New("existing app server unavailable")

func controlSocket(home string) string {
	// Older handshakes omit codexHome. Resolve it as for a new local connection.
	if home == "" {
		home = os.Getenv("CODEX_HOME")
		if home == "" {
			user, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			home = filepath.Join(user, ".codex")
		}
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, "app-server-control", "app-server-control.sock")
}

// CatalogIdentity observes the management endpoint and local configuration
// metadata. It never reads credentials or starts a daemon.
func CatalogIdentity() string {
	socket := controlSocket("")
	home := filepath.Dir(filepath.Dir(socket))
	id := socket
	for _, path := range []string{socket, filepath.Join(home, "auth.json"), filepath.Join(home, "config.toml")} {
		if info, err := os.Stat(path); socket != "" && err == nil {
			id += fmt.Sprintf(":%d:%d", info.ModTime().UnixNano(), info.Size())
		} else {
			id += ":-"
		}
	}
	return id
}

// Prefer an already listening standard control socket. This does not launch an
// app or daemon, inspect private app IPC, or require a CLI binary to connect.
func connectExisting(ctx context.Context, path string) (connection, error) {
	if runtime.GOOS == "darwin" || ((runtime.GOOS == "linux" || runtime.GOOS == "windows") && path != "") {
		if path == "" {
			path = controlSocket("")
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, errors.Join(errExistingServer, err)
		}
		if !filepath.IsAbs(path) || info.Mode()&os.ModeSocket == 0 {
			return nil, errExistingServer
		}
		conn, err := dialExisting(ctx, path)
		if err != nil {
			return nil, errors.Join(errExistingServer, err)
		}
		return conn, nil // Closing this client must never stop the shared server.
	}
	return nil, errExistingServer
}

type socketConnection struct {
	endpoint string
	peer     socketPeerIdentity // Captured before the WebSocket wraps the Unix connection.
	net.Conn
	ws     *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	frame  io.Reader
}

type socketPeerIdentity struct {
	PID        int
	AuditToken [8]uint32 // macOS kernel token; zero on platforms that use pidfd.
	HasToken   bool
}

func dialExisting(ctx context.Context, path string) (*socketConnection, error) {
	dialer := &net.Dialer{}
	var peer atomic.Value
	peer.Store(socketPeerIdentity{})
	httpTransport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			peer.Store(readSocketPeerIdentity(conn))
		}
		return conn, err
	}}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPClient: &http.Client{Transport: httpTransport}})
	defer httpTransport.CloseIdleConnections()
	if err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	conn := websocket.NetConn(life, ws, websocket.MessageText)
	// Native tool payload size does not limit Bot availability. Stream frames;
	// the wire projector discards tool bytes before allocating an envelope.
	ws.SetReadLimit(-1)
	return &socketConnection{Conn: conn, ws: ws, ctx: life, cancel: cancel, endpoint: "unix://" + filepath.ToSlash(path), peer: peer.Load().(socketPeerIdentity)}, nil
}

func (s *socketConnection) terminalEndpoint() string { return s.endpoint }

// The shared transport carries one JSON object per text frame, not JSONL. Add a
// delimiter only at this adapter boundary so the existing correlated RPC reader
// retains its limits and server-request sequencing.
func (s *socketConnection) Read(b []byte) (int, error) {
	if s.frame == nil {
		kind, data, err := s.ws.Reader(s.ctx)
		if err != nil {
			switch {
			case errors.Is(err, websocket.ErrMessageTooBig):
				return 0, ErrFrameTooLarge
			case errors.Is(err, syscall.ECONNRESET):
				return 0, ErrWebSocketReset
			case websocket.CloseStatus(err) != -1:
				return 0, ErrWebSocketClose
			default:
				return 0, classifyReadError(err)
			}
		}
		if kind != websocket.MessageText {
			return 0, ErrProtocol
		}
		s.frame = data
	}
	n, err := s.frame.Read(b)
	if errors.Is(err, io.EOF) {
		s.frame = nil
		if n == 0 {
			b[0] = '\n'
			return 1, nil
		}
		return n, nil
	}
	return n, err
}
func (s *socketConnection) framedJSON() {}
func (s *socketConnection) Close() error {
	s.cancel()
	_ = s.ws.CloseNow()
	return s.Conn.Close()
}
