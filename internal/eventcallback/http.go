package eventcallback

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const callbackPathPrefix = "/v1/callbacks/"

type listenerState struct {
	Listen string `json:"listen"`
}

// Server exposes the write-only loopback HTTP ingress for single-use callback
// tickets. No read, list, or ticket-renewal endpoints exist on this listener.
type Server struct {
	store     *Store
	http      *http.Server
	addr      string
	port      string
	closeOnce sync.Once
	done      chan struct{}
}

// Never publish a replacement address. Existing senders only know the
// original endpoint and the host cannot update them.
func listen(store *Store, addr string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(addr)
	s := &Server{
		store: store,
		addr:  addr,
		port:  port,
		done:  make(chan struct{}),
	}
	s.http = &http.Server{
		Handler:           s.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	go func() {
		defer close(s.done)
		_ = s.http.Serve(ln)
	}()
	return s, nil
}

func readSavedLoopback(path string) string {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var cfg listenerState
	if json.Unmarshal(raw, &cfg) != nil {
		return ""
	}
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil || n <= 0 || n > 65535 {
		return ""
	}
	if host != "127.0.0.1" || strconv.Itoa(n) != port {
		return ""
	}
	return cfg.Listen
}

func (s *Server) Close() error {
	var err error
	s.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = s.http.Shutdown(ctx)
		if err != nil {
			err = errors.Join(err, s.http.Close())
		}
		<-s.done
	})
	return err
}

func (s *Server) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Enforce strict local loopback origin and anti-DNS-rebinding checks.
		if !isLoopbackPeer(r.RemoteAddr) {
			writeHTTPError(w, http.StatusForbidden, "loopback_required", "callback ingress accepts loopback peers only")
			return
		}
		if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			writeHTTPError(w, http.StatusForbidden, "browser_origin_rejected", "browser cross-origin requests are not allowed")
			return
		}
		if !s.validLoopbackHost(r.Host) {
			writeHTTPError(w, http.StatusForbidden, "invalid_host", "host header must target the local loopback listener")
			return
		}

		if !strings.HasPrefix(r.URL.Path, callbackPathPrefix) {
			writeHTTPError(w, http.StatusNotFound, "not_found", "unknown callback route")
			return
		}
		ticketID := strings.TrimPrefix(r.URL.Path, callbackPathPrefix)
		if ticketID == "" || strings.Contains(ticketID, "/") || len(ticketID) > 128 {
			writeHTTPError(w, http.StatusNotFound, "not_found", "unknown callback route")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeHTTPError(w, http.StatusMethodNotAllowed, "method_not_allowed", "only POST delivery is supported")
			return
		}

		token, ok := parseBearerToken(r.Header.Get("Authorization"))
		if !ok {
			writeHTTPError(w, http.StatusUnauthorized, "invalid_ticket", "missing or invalid bearer delivery ticket")
			return
		}

		// Authenticate the ticket and check non-body lifecycle gates before
		// parsing Content-Type or allocating/reading request body bytes.
		if err := s.store.AuthorizeDelivery(ticketID, token); err != nil {
			s.writeDeliveryError(w, err)
			return
		}

		contentType, ok := normalizeContentType(r.Header.Get("Content-Type"))
		if !ok {
			writeHTTPError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json, text/*, or application/x-www-form-urlencoded")
			return
		}

		maxBytes := int64(s.store.Options().MaxBodyBytes)
		if r.ContentLength > maxBytes {
			writeHTTPError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "callback body exceeds the maximum allowed size")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeHTTPError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "callback body exceeds the maximum allowed size")
				return
			}
			writeHTTPError(w, http.StatusBadRequest, "read_failed", "failed to read request body")
			return
		}

		receipt, _, err := s.store.Deliver(ticketID, token, contentType, body)
		if err != nil {
			s.writeDeliveryError(w, err)
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"status":      "accepted",
			"receiptId":   receipt.ReceiptID,
			"callbackId":  receipt.CallbackID,
			"receivedAt":  receipt.ReceivedAt.Format(time.RFC3339Nano),
			"bytes":       receipt.Bytes,
			"sha256":      receipt.SHA256,
			"contentType": receipt.ContentType,
		})
	})
}

func (s *Server) validLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	h, p, err := net.SplitHostPort(host)
	if err != nil {
		return false
	}
	if p != s.port {
		return false
	}
	return h == "127.0.0.1" || strings.EqualFold(h, "localhost") || h == "::1"
}

func isLoopbackPeer(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseBearerToken(header string) (string, bool) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(rest)
	if token == "" || len(token) > 256 || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

func normalizeContentType(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "text/plain", true
	}
	mediaType, params, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", false
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if cs := strings.TrimSpace(params["charset"]); cs != "" && !strings.EqualFold(cs, "utf-8") && !strings.EqualFold(cs, "utf8") {
		return "", false
	}
	if mediaType == "application/json" || strings.HasPrefix(mediaType, "text/") || mediaType == "application/x-www-form-urlencoded" {
		return mediaType, true
	}
	return "", false
}

func (s *Server) writeDeliveryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidTicket):
		writeHTTPError(w, http.StatusUnauthorized, "invalid_ticket", err.Error())
	case errors.Is(err, ErrTicketRevoked):
		writeHTTPError(w, http.StatusGone, "ticket_revoked", err.Error())
	case errors.Is(err, ErrTicketExpired):
		writeHTTPError(w, http.StatusGone, "ticket_expired", err.Error())
	case errors.Is(err, ErrTicketUsed):
		writeHTTPError(w, http.StatusConflict, "ticket_already_used", err.Error())
	case errors.Is(err, ErrPayloadTooLarge):
		writeHTTPError(w, http.StatusRequestEntityTooLarge, "payload_too_large", err.Error())
	case errors.Is(err, ErrInvalidPayload):
		writeHTTPError(w, http.StatusBadRequest, "invalid_payload", err.Error())
	case errors.Is(err, ErrInboxFull):
		writeHTTPError(w, http.StatusTooManyRequests, "inbox_full", err.Error())
	case errors.Is(err, ErrInboxStorageFull):
		writeHTTPError(w, http.StatusInsufficientStorage, "inbox_storage_full", err.Error())
	case errors.Is(err, ErrStoreClosed):
		writeHTTPError(w, http.StatusServiceUnavailable, "service_unavailable", "callback ingress is shutting down")
	default:
		writeHTTPError(w, http.StatusInternalServerError, "storage_error", "callback delivery failed")
	}
}

func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	b, _ := json.Marshal(value)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
