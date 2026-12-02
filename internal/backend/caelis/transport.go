// Package caelis projects the versioned public Caelis Control HTTP/SSE API.
package caelis

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/wirejson"
)

type client struct {
	origin, token string
	http          *http.Client
	residentACP   bool
}
type remoteError struct {
	Status       int
	Code         string
	path, detail string
}

func (e *remoteError) Error() string {
	return fmt.Sprintf("Caelis 请求未完成（HTTP %d，%s）", e.Status, e.Code)
}

// WorkRejectionDetail preserves native refusal context without broadening Error.
func (e *remoteError) WorkRejectionDetail() string { return e.detail }

func newClient(origin, token string) (*client, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("仅支持本机 Caelis Control 服务")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || token == "" {
		return nil, errors.New("Caelis 本机地址或认证无效")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.ResponseHeaderTimeout = 20 * time.Second
	return &client{origin: strings.TrimRight(origin, "/"), token: token, http: &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *client) request(ctx context.Context, method, path string, body any, op, revision string, lastEvent ...string) (*http.Response, error) {
	return c.requestMedia(ctx, method, path, body, op, revision, "", lastEvent...)
}
func (c *client) requestMedia(ctx context.Context, method, path string, body any, op, revision, accept string, lastEvent ...string) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		r = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, c.origin+"/api/control/v1"+path, r)
	if e != nil {
		return nil, e
	}
	// net/http treats Idempotency-Key as replayable on a reused connection.
	// The durable Control journal, not transport retry, owns mutation recovery.
	if method != "GET" {
		req.GetBody = nil
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if len(lastEvent) > 0 && lastEvent[0] != "" {
		req.Header.Set("Last-Event-ID", lastEvent[0])
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if op != "" {
		req.Header.Set("Idempotency-Key", op)
	}
	if revision != "" {
		req.Header.Set("If-Match", `"`+revision+`"`)
	}
	do := c.http.Do
	if method == http.MethodPost && strings.HasSuffix(path, "/prompt") {
		do = c.doPrompt
	}
	res, e := do(req)
	if e == api.ErrSystemDispatchExpired {
		return nil, e
	}
	if e != nil {
		return nil, errors.New("Caelis 连接中断，操作结果需要核对")
	}
	return res, nil
}

func (c *client) doPrompt(req *http.Request) (*http.Response, error) {
	parent := req.Context()
	left, guarded := api.SystemDispatchTimeLeft(parent)
	if !guarded {
		return c.http.Do(req)
	}
	if left <= 0 {
		return nil, api.ErrSystemDispatchExpired
	}
	// Prompt requests use jsonTimeout, whose parent stays live through the
	// response body. Only cancel this child while no connection has been admitted.
	ctx, cancel := context.WithCancel(parent)
	var mu sync.Mutex
	var admitted, expired bool
	timer := time.AfterFunc(left, func() {
		mu.Lock()
		defer mu.Unlock()
		if !admitted && api.SystemDispatchExpired(parent) {
			expired = true
			cancel()
		}
	})
	defer timer.Stop()
	trace := &httptrace.ClientTrace{GotConn: func(conn httptrace.GotConnInfo) {
		mu.Lock()
		defer mu.Unlock()
		if !admitted && (expired || api.SystemDispatchExpired(parent)) {
			expired = true
			cancel()
			// Control uses loopback HTTP/1. The exclusive connection has
			// just been assigned, and its request write has not been queued.
			// Close it here because cancellation alone can race the writer.
			_ = conn.Conn.Close()
			return
		}
		admitted = true
		timer.Stop()
	}}
	res, err := c.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err != nil {
		timer.Stop()
		mu.Lock()
		wasExpired := expired
		mu.Unlock()
		cancel()
		if wasExpired {
			return nil, api.ErrSystemDispatchExpired
		}
	}
	return res, err
}
func (c *client) json(ctx context.Context, method, path string, body, out any, op, rev string) error {
	return c.jsonTimeout(ctx, method, path, body, out, op, rev, 30*time.Second)
}
func (c *client) jsonTimeout(ctx context.Context, method, path string, body, out any, op, rev string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, e := c.request(ctx, method, path, body, op, rev)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	b, e := io.ReadAll(io.LimitReader(res.Body, 64<<20+1))
	if e != nil || len(b) > 64<<20 {
		return errors.New("Caelis 响应不完整或超过限制")
	}
	// Typed outcomes remain authoritative even on HTTP 400/409/202.
	if op != "" {
		if target, ok := out.(*wire.CommandResult); ok {
			var result wire.CommandResult
			if json.Unmarshal(b, &result) == nil && result.OperationId == op && result.Outcome != "" {
				*target = result
				return nil
			}
		}
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var err struct {
			Code    string `json:"code"`
			Message string `json:"error"`
		}
		_ = json.Unmarshal(b, &err)
		if len(err.Code) > 80 {
			err.Code = "request_failed"
		}
		return &remoteError{Status: res.StatusCode, Code: err.Code, path: path, detail: err.Message}
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(b, out) != nil {
		return errors.New("Caelis 响应格式不兼容")
	}
	return nil
}

type frame struct {
	event, id string
	data      []byte
}

func readFrame(scan *bufio.Scanner) (frame, error) {
	var f frame
	for scan.Scan() {
		l := scan.Text()
		if l == "" {
			if len(f.data) > 0 {
				return f, nil
			}
			continue
		}
		if strings.HasPrefix(l, "event:") {
			f.event = strings.TrimSpace(l[6:])
		}
		if strings.HasPrefix(l, "id:") {
			f.id = strings.TrimSpace(l[3:])
		}
		if strings.HasPrefix(l, "data:") {
			f.data = append(f.data, strings.TrimSpace(l[5:])...)
			f.data = append(f.data, '\n')
			if len(f.data) > 8<<20 {
				return f, errors.New("事件超过限制")
			}
		}
	}
	if scan.Err() != nil {
		return f, scan.Err()
	}
	return f, io.EOF
}

// Stream JSON data without retaining native tool images or output. Lifecycle,
// cursor, approval and command evidence stay in the canonical envelope.
func readThinFrame(r *bufio.Reader, worker ...bool) (frame, error) {
	var f frame
	for {
		peek, err := r.Peek(1)
		if err != nil {
			return f, err
		}
		if peek[0] == '\n' || peek[0] == '\r' {
			b, _ := r.ReadByte()
			if b == '\r' {
				if next, e := r.Peek(1); e == nil && next[0] == '\n' {
					_, _ = r.ReadByte()
				}
			}
			if len(f.data) > 0 {
				return f, nil
			}
			continue
		}
		line, err := r.ReadSlice(':')
		if err != nil {
			return f, err
		}
		field := strings.TrimSpace(string(line[:len(line)-1]))
		if field == "data" {
			read := wirejson.Read
			if len(worker) > 0 && worker[0] {
				read = wirejson.ReadWorkerFeed
			}
			data, _, err := read(r)
			if err != nil {
				return f, err
			}
			f.data = append(f.data, data...)
			// Canonical delivery is one JSON value; consume its line terminator.
			if _, err = r.ReadString('\n'); err != nil {
				return f, err
			}
		} else {
			value, err := r.ReadString('\n')
			if err != nil {
				return f, err
			}
			if field == "event" {
				f.event = strings.TrimSpace(value)
			}
			if field == "id" {
				f.id = strings.TrimSpace(value)
			}
		}
		peek, err = r.Peek(1)
		if err != nil {
			return f, err
		}
		if peek[0] == '\n' {
			_, _ = r.ReadByte()
			if len(f.data) > 0 {
				return f, nil
			}
		}
	}
}
func (c *client) stream(ctx context.Context, path, cursor string, apply func(frame) error, worker ...bool) error {
	// Reconnect prepares an atomic history snapshot before sending headers. Large
	// existing conversations can exceed the ordinary JSON request's header wait.
	// Give this observation its own bounded wait without changing the shared
	// transport or imposing a deadline on a healthy, idle event stream.
	observation, closeTransport := c.observationClient()
	defer closeTransport()
	res, e := observation.requestMedia(ctx, "GET", path, nil, "", "", "text/event-stream", cursor)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode != 200 || kind != "text/event-stream" {
		return errors.New("Caelis 状态订阅不可用")
	}
	reader := bufio.NewReaderSize(res.Body, 65536)
	for {
		f, e := readThinFrame(reader, worker...)
		if e != nil {
			return e
		}
		if e = apply(f); e != nil {
			return e
		}
	}
}

// Observation waits share neither ordinary request deadlines nor transport
// mutation retries. Their parent context always owns cancellation.
func (c *client) observationClient() (*client, func()) {
	transport := c.http.Transport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 2 * time.Minute
	httpClient := *c.http
	httpClient.Transport, httpClient.Timeout = transport, 0
	observation := *c
	observation.http = &httpClient
	return &observation, transport.CloseIdleConnections
}
func idPath(id string) string { return url.PathEscape(id) }
