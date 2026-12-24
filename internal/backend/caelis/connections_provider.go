package caelis

import (
	"bufio"
	"encoding/json"
	"mime"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
)

func (f *connectionFlow) failureReason(result wire.CommandResult) string {
	if f.request.Choice != "chatgpt" || f.request.Kind != "account" {
		return ""
	}
	if result.Outcome == "conflicted" {
		return "configurationChanged"
	}
	switch result.ErrorKind {
	case "chatgpt_version":
		return "updateRequired"
	case "chatgpt_storage", "chatgpt_corrupt":
		return "accountStorage"
	case "chatgpt_listener":
		return "callbackUnavailable"
	}
	if result.ErrorCode == "cancelled" {
		return "cancelled"
	}
	return "signInFailed"
}

func (f *connectionFlow) accountModels() {
	fail := func() {
		f.update(func(v *api.RuntimeFlow) {
			v.Stage = "failed"
			v.Reason = "catalogUnavailable"
			v.Authorization = nil
			v.Title, v.Message = "", ""
		})
	}
	endpoints, err := rawCatalog(f.ctx, f.client, "connect-baseurl:"+f.request.Choice)
	if err != nil || len(endpoints) == 0 {
		fail()
		return
	}
	f.request.BaseURL = endpoints[0].Value
	payload, _ := json.Marshal(map[string]string{"provider": f.request.Choice, "base_url": f.request.BaseURL})
	models, err := rawCatalog(f.ctx, f.client, "connect-model:"+url.QueryEscape(string(payload)))
	if err != nil {
		fail()
		return
	}
	f.update(func(v *api.RuntimeFlow) {
		v.Stage = "models"
		v.Title = "选择账号模型"
		v.Authorization = nil
		v.Message = ""
		v.Reason = ""
		for _, m := range models {
			if m.Value == "" {
				continue
			}
			v.Models = append(v.Models, api.RuntimeFlowModel{ID: m.Value, Name: value(m.Display), Description: value(m.Detail), Parameters: connectionModelParameters(m)})
		}
		if len(v.Models) == 0 {
			v.Stage = "failed"
			v.Reason = "noNewModels"
		}
	})
}

// Keep the extension local until the released Control schema includes it.
func (f *connectionFlow) signInChatGPT() {
	op := f.setOperation()
	f.mu.Lock()
	f.signInOperation = op
	f.mu.Unlock()
	request := struct {
		wire.ConnectModelRequest
		AuthenticateOnly bool `json:"authenticate_only"`
	}{wire.ConnectModelRequest{Config: wire.ConnectConfig{Provider: "chatgpt"}, OperationId: &op, ExpectedRevision: &f.revision}, true}
	f.authenticate(op, request, f.accountModels)
}

func validChatGPTLogin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "auth.openai.com" || u.User != nil || u.EscapedPath() != "/api/accounts/authorize" || u.Fragment != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["redirect_uri"]) != 1 || len(q["state"]) != 1 || q.Get("state") == "" {
		return false
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.User != nil || redirect.EscapedPath() != "/auth/callback" || redirect.RawQuery != "" || redirect.Fragment != "" {
		return false
	}
	port, err := strconv.ParseUint(redirect.Port(), 10, 16)
	return err == nil && port > 0
}

func (f *connectionFlow) setOperation() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.operation = "connection-" + f.view.ID + "-" + f.view.Revision
	return f.operation
}
func (f *connectionFlow) connectProvider(model, secret string, oauth bool) {
	op := f.setOperation()
	config := wire.ConnectConfig{Provider: f.request.Choice, Model: model, ImageInput: f.request.ImageInput, ReasoningLevels: f.request.ReasoningLevels}
	if f.request.ContextWindowTokens > 0 {
		config.ContextWindowTokens = &f.request.ContextWindowTokens
	}
	if f.request.MaxOutputTokens > 0 {
		config.MaxOutputTokens = &f.request.MaxOutputTokens
	}
	if f.request.BaseURL != "" {
		config.BaseUrl = &f.request.BaseURL
	}
	if secret != "" {
		config.ApiKey = &secret
	}
	request := wire.ConnectModelRequest{Config: config, OperationId: &op, ExpectedRevision: &f.revision}
	if !oauth {
		var result wire.CommandResult
		err := f.client.jsonTimeout(f.ctx, "POST", "/configuration/connect-model", request, &result, op, string(f.revision), 10*time.Minute)
		secret = ""
		if f.result(result, err) {
			f.complete()
		}
		return
	}
	f.authenticate(op, request, f.complete)
}

func (f *connectionFlow) authenticate(op string, request any, committed func()) {
	response, err := f.client.requestMedia(f.ctx, "POST", "/configuration/connect-model", request, op, string(f.revision), "text/event-stream")
	if err != nil {
		f.unknown()
		return
	}
	defer response.Body.Close()
	media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if media != "text/event-stream" || response.StatusCode != 200 {
		f.unknown()
		return
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var sequence uint64
	for {
		frame, err := readFrame(scanner)
		if err != nil {
			f.unknown()
			return
		}
		if frame.event != "model_authentication" {
			continue
		}
		var snapshot wire.ModelAuthenticationSnapshot
		if json.Unmarshal(frame.data, &snapshot) != nil || snapshot.OperationId != op {
			f.unknown()
			return
		}
		next, err := strconv.ParseUint(string(snapshot.Sequence), 10, 64)
		if err != nil || next == 0 || next < sequence {
			f.unknown()
			return
		}
		if next == sequence {
			continue
		}
		sequence = next
		if snapshot.Phase == "finished" || snapshot.Result != nil {
			if snapshot.Phase != "finished" || snapshot.Result == nil {
				f.unknown()
				return
			}
			if f.result(*snapshot.Result, nil) {
				committed()
			}
			return
		}
		if f.request.Choice == "chatgpt" && (value(snapshot.VerificationUrl) != "" && !validChatGPTLogin(value(snapshot.VerificationUrl)) || snapshot.ChallengeId != nil || snapshot.UserCode != nil || snapshot.Prompt != nil) {
			f.unknown()
			return
		}
		f.mu.Lock()
		if f.ctx.Err() != nil {
			f.mu.Unlock()
			f.unknown()
			return
		}
		f.challenge = value(snapshot.ChallengeId)
		f.view.Stage = "authorization"
		f.view.Title = "完成浏览器授权"
		f.view.Message = "登录信息由 Caelis 保存。完成后会自动继续。"
		expiry := f.created.Add(10 * time.Minute)
		if f.request.Choice == "chatgpt" {
			// Core bounds the loopback callback separately from the connection flow.
			expiry = f.created.Add(5 * time.Minute)
		}
		f.view.Authorization = &api.RuntimeAuthorization{URL: value(snapshot.VerificationUrl), UserCode: value(snapshot.UserCode), InputLabel: value(snapshot.Prompt), CanSubmit: f.challenge != "", ExpiresAt: expiry.Format(time.RFC3339)}
		if strings.TrimSpace(value(snapshot.VerificationUrl)) == "" && f.challenge == "" {
			f.view.Stage = "preparing"
			f.view.Title = "正在连接模型"
		}
		f.publishLocked()
		f.mu.Unlock()
	}
}
