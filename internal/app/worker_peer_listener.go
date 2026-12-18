package app

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/localstate"
	"github.com/caelis-labs/caelis-bot/internal/workerpeer"
)

type peerListenerConfig struct {
	// Dedicated and Address were automatically persisted before opt-in existed.
	// Neither is evidence that the user enabled incoming work.
	Enabled   bool   `json:"enabled"`
	Listen    string `json:"listen"`
	Address   string `json:"address,omitempty"`
	Dedicated bool   `json:"dedicated,omitempty"`
}

func readPeerListener(path string) (peerListenerConfig, error) {
	var c peerListenerConfig
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if json.Unmarshal(b, &c) != nil {
		return c, errors.New("worker_listener_invalid")
	}
	if !c.Dedicated {
		return peerListenerConfig{Enabled: c.Enabled}, nil
	}
	return validatePeerListener(c)
}
func validatePeerListener(c peerListenerConfig) (peerListenerConfig, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(c.Listen))
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || n < 0 || n > 65535 || host != "localhost" && host != "" && net.ParseIP(host) == nil {
		return c, errors.New("worker_listener_invalid")
	}
	c.Listen = net.JoinHostPort(host, strconv.Itoa(n))
	if c.Address != "" {
		c.Address, err = workerpeer.Address(c.Address)
		if err != nil {
			return c, err
		}
		u, _ := url.Parse(c.Address)
		if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsUnspecified() {
			return c, errors.New("worker_reachable_address_required")
		}
	}
	if ip := net.ParseIP(host); (host == "" || ip != nil && ip.IsUnspecified()) && c.Address == "" {
		return c, errors.New("worker_reachable_address_required")
	}
	return c, nil
}

// A mounted web server keeps serving the browser. Only its authenticated
// worker routes change admission. Native desktop owns a dedicated socket.
func (a *Application) SetWorkerReception(enabled bool) error {
	p := a.peer
	if p == nil {
		return errors.New("worker_peer_state_unavailable")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || enabled && p.server == nil {
		return errors.New("worker_peer_state_unavailable")
	}
	c := p.configuration
	if p.configurationErr != nil {
		if enabled {
			return errors.New("worker_listener_unavailable")
		}
		c = peerListenerConfig{}
	}
	c.Enabled = enabled
	if enabled && !p.mounted {
		if p.http != nil {
			return nil
		}
		return a.replacePeerListenerLocked(c)
	}
	if err := a.savePeerListener(c); err != nil {
		return err
	}
	p.configuration, p.configurationErr = c, nil
	if !enabled && p.http != nil {
		old, ln := p.http, p.listener
		p.http, p.listener, p.listen, p.address = nil, nil, "", ""
		return closePeerSocket(old, ln)
	}
	return nil
}

// Serve can still be waiting for its first timeslice at switch-off.
func closePeerSocket(server *http.Server, ln net.Listener) error {
	err := server.Close()
	if ln != nil {
		if e := ln.Close(); e != nil && !errors.Is(e, net.ErrClosed) {
			return errors.Join(err, e)
		}
	}
	return err
}

func (a *Application) savePeerListener(c peerListenerConfig) error {
	path := filepath.Join(a.root, "WorkerPeers", "listener.json")
	if err := localstate.WriteConfirmed(path, c); err != nil {
		// Parent sync can fail after replace. Reconcile the published value
		// before deciding whether to retain the previous live listener.
		if w, ok := errors.AsType[*localstate.WriteError](err); ok && w.MayHavePublished {
			if observed, e := readPeerListener(path); e == nil && observed == c {
				return nil
			}
		}
		return errors.New("worker_listener_save_failed")
	}
	return nil
}

// The caller holds peer.mu and has verified no dedicated server exists.
// Begin serving only after the explicit preference and address are saved.
func (a *Application) replacePeerListenerLocked(c peerListenerConfig) error {
	if !c.Enabled {
		return errors.New("worker_listener_disabled")
	}
	if !c.Dedicated {
		c = peerListenerConfig{Listen: "0.0.0.0:9317", Dedicated: true, Enabled: true}
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		if peerListenerAddressInUse(err) {
			return errors.New("worker_listener_in_use")
		}
		return errors.New("worker_listener_unavailable")
	}
	c.Listen = ln.Addr().String()
	if c.Address == "" {
		addresses := peerNetworkAddresses(c.Listen)
		c.Address = addresses[0]
	}
	if c != a.peer.configuration {
		if err = a.savePeerListener(c); err != nil {
			ln.Close()
			return err
		}
	}
	server := &http.Server{Handler: a.peer.server, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	a.peer.listener = ln
	a.peer.http, a.peer.listen, a.peer.address = server, c.Listen, "http://"+c.Listen
	a.peer.configuration, a.peer.configurationErr = c, nil
	go func() {
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.peer.mu.Lock()
			if a.peer.http == server {
				a.peer.http, a.peer.listener = nil, nil
				a.peer.configurationErr = errors.New("worker_listener_unavailable")
			}
			a.peer.mu.Unlock()
		}
	}()
	return nil
}

// Local interface enumeration is only publication, not discovery or trust.
// All advertised addresses reach the same independently authenticated listener.
func peerNetworkAddresses(listen string) []string {
	host, port, _ := net.SplitHostPort(listen)
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	addresses := []string{}
	interfaces, _ := net.InterfaceAddrs()
	for _, address := range interfaces {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil && ip.To4() != nil && ip.IsGlobalUnicast() && !ip.IsLoopback() {
			addresses = append(addresses, "http://"+net.JoinHostPort(ip.String(), port))
		}
	}
	slices.Sort(addresses)
	addresses = slices.Compact(addresses)
	// No network interface: loopback still works with an externally prepared
	// tunnel.
	return append(addresses, "http://127.0.0.1:"+port)
}
