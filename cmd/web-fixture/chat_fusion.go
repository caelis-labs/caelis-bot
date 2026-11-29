//go:build webfixture

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/desktop"
	"github.com/caelis-labs/caelis-bot/internal/localstate"
)

type fusionDelivery struct {
	Owner, ID, Text, ModelText, Fence string
}

type fusionOwner struct {
	api.Engine
	mu         sync.Mutex
	owner      string
	path       string
	snapshot   api.Snapshot
	deliveries []fusionDelivery
	gate       chan struct{}
	observe    func(api.Snapshot)
}

func (o *fusionOwner) Snapshot() api.Snapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.snapshot
	out.Items = append([]api.Item(nil), out.Items...)
	return out
}

func (o *fusionOwner) Connect(context.Context) error { return nil }
func (o *fusionOwner) Close(context.Context) error   { return nil }

func (o *fusionOwner) Submit(ctx context.Context, input api.Submission, _ []api.InputFile) (api.Receipt, error) {
	o.mu.Lock()
	if input.SystemOwner != "" && input.SystemOwner != o.owner {
		o.mu.Unlock()
		return api.Receipt{ID: input.ID, Outcome: "rejected", Deferred: true}, nil
	}
	o.deliveries = append(o.deliveries, fusionDelivery{o.owner, input.ID, input.Text, input.ModelInputText(), input.SystemOwner})
	err := localstate.Write(o.path, o.deliveries)
	gate := o.gate
	o.mu.Unlock()
	if err != nil {
		return api.Receipt{}, err
	}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return api.Receipt{}, ctx.Err()
		}
	}
	receipt := api.Receipt{ID: input.ID, Outcome: "accepted"}
	o.mu.Lock()
	o.snapshot.LastReceipt = receipt
	o.snapshot.Revision++
	o.snapshot.Items = append(o.snapshot.Items, api.Item{ID: input.ID, RequestID: input.ID, Kind: "user", Text: input.ModelInputText(), Status: "completed"})
	o.mu.Unlock()
	o.observe(o.Snapshot())
	return receipt, nil
}

func serveChatFusion(root, assets, addr string) error {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	owners := map[string]*fusionOwner{}
	for _, name := range []string{"A", "B"} {
		owner := &fusionOwner{owner: "fixture-session-" + name, path: filepath.Join(root, "deliveries-"+name+".json")}
		owner.snapshot = api.Snapshot{RuntimeOwner: owner.owner, Connection: "ready", CanSend: true, Phase: "idle", Revision: 1,
			Items: []api.Item{}, Approvals: []api.Approval{}, Reviews: []api.Review{}, References: []api.Reference{}}
		if data, err := os.ReadFile(owner.path); err == nil {
			if err := json.Unmarshal(data, &owner.deliveries); err != nil {
				return err
			}
		}
		owners[name] = owner
	}
	active := "A"
	path := filepath.Join(root, "selected")
	if data, err := os.ReadFile(path); err == nil && owners[string(data)] != nil {
		active = string(data)
	}
	b, surface, err := desktop.NewWebFixture(root, owners[active])
	if err != nil {
		return err
	}
	defer b.Shutdown()
	b.ConfigureInitialization(&engine{})
	b.SetResidentEngines(func() []api.Engine { return []api.Engine{owners["A"], owners["B"]} })
	for _, owner := range owners {
		owner.observe = b.ObserveChat
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServer(http.Dir(assets)))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /wails/runtime.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(`export const Call={async ByName(name,...args){
			const method=name.split('/').at(-1).replace('.Service.','.');
			const response=await fetch('/fixture/native',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({method,args})});
			if(!response.ok)throw new Error('fixture method failed: '+method);
			return response.json();
		}};`))
	})
	serveFusionNative(mux, map[string]any{
		"desktop.LanguagePreferences": surface.LanguagePreferences,
		"desktop.DisplayPreferences":  surface.DisplayPreferences,
		"desktop.Plugins":             func() map[string]any { return map[string]any{"items": []any{}} },
		"desktop.HistoryVisible":      func() bool { return true },
		"desktop.SurfaceReady":        func(string) {},
		"desktop.LocalChatSnapshot":   b.ChatSnapshot,
		"desktop.DraftFiles":          surface.DraftFiles,
		"backend.Draft":               b.Draft,
		"backend.SaveDraft":           b.SaveDraft,
		"backend.Submit":              b.Submit,
		"backend.SubmitChatAnswers":   b.SubmitChatAnswers,
		"backend.LoadEarlier":         b.LoadEarlier,
	})
	var selection sync.Mutex
	mux.HandleFunc("POST /fixture/chat", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Action, Owner string
			Item          api.Item
			Ready         bool
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input); err != nil {
			http.Error(w, "bad fixture input", 400)
			return
		}
		owner := owners[input.Owner]
		if owner == nil {
			http.Error(w, "fixture owner missing", 400)
			return
		}
		switch input.Action {
		case "item":
			owner.mu.Lock()
			owner.snapshot.Revision++
			owner.mu.Unlock()
			b.ObserveChat(api.Snapshot{RuntimeOwner: owner.owner, Items: []api.Item{input.Item}})
		case "ready":
			owner.mu.Lock()
			owner.snapshot.CanSend = input.Ready
			owner.snapshot.Revision++
			owner.mu.Unlock()
		case "select":
			selection.Lock()
			binding := b.CurrentRuntimeBinding()
			binding.Engine = owner
			err := b.CommitRuntime(r.Context(), binding, false, func() error {
				if err := os.WriteFile(path, []byte(input.Owner), 0600); err != nil {
					return err
				}
				active = input.Owner
				return nil
			}, nil, nil)
			selection.Unlock()
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
		case "block":
			owner.mu.Lock()
			owner.gate = make(chan struct{})
			owner.mu.Unlock()
		case "release":
			owner.mu.Lock()
			if owner.gate != nil {
				close(owner.gate)
				owner.gate = nil
			}
			owner.mu.Unlock()
		case "state":
			selection.Lock()
			selected := active
			selection.Unlock()
			var received = map[string][]fusionDelivery{}
			for id, target := range owners {
				target.mu.Lock()
				received[id] = append([]fusionDelivery{}, target.deliveries...)
				target.mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"active": selected, "received": received, "items": b.Snapshot().Items})
			return
		default:
			http.Error(w, "unknown fixture event", 400)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := os.WriteFile(filepath.Join(root, "origin"), []byte(origin), 0600); err != nil {
		return err
	}
	httpServer := &http.Server{Handler: mux}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(signals)
	stop := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}
	go func() {
		<-signals
		stop()
	}()
	err = httpServer.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// This fixture-only transport calls exactly the allowlisted production service
// methods. Native OS window and file-picker calls have no effect here.
func serveFusionNative(mux *http.ServeMux, methods map[string]any) {
	contextType := reflect.TypeFor[context.Context]()
	errorType := reflect.TypeFor[error]()
	mux.HandleFunc("POST /fixture/native", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string
			Args   []json.RawMessage
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&request); err != nil {
			http.Error(w, "invalid fixture invocation", http.StatusBadRequest)
			return
		}
		handler, ok := methods[request.Method]
		if !ok {
			_ = json.NewEncoder(w).Encode(nil) // Unused native shell methods.
			return
		}
		fn := reflect.ValueOf(handler)
		var args []reflect.Value
		j := 0
		for i := 0; i < fn.Type().NumIn(); i++ {
			in := fn.Type().In(i)
			if in == contextType {
				args = append(args, reflect.ValueOf(r.Context()))
				continue
			}
			value := reflect.New(in)
			if j >= len(request.Args) || json.Unmarshal(request.Args[j], value.Interface()) != nil {
				http.Error(w, "malformed fixture argument", http.StatusBadRequest)
				return
			}
			args = append(args, value.Elem())
			j++
		}
		var result any
		for _, value := range fn.Call(args) {
			if value.Type() == errorType {
				if !value.IsNil() {
					http.Error(w, "service refused fixture call", http.StatusConflict)
					return
				}
			} else {
				result = value.Interface()
			}
		}
		_ = json.NewEncoder(w).Encode(result)
	})
}
