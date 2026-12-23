package caelis

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
	"github.com/caelis-labs/caelis-bot/internal/backend/caelis/wire"
	"github.com/caelis-labs/caelis-bot/internal/botworkspace"
)

const residentVersion = "caelis-bot-resident-v1"

func (*Session) ApplicationCapabilities() api.ApplicationCapabilities {
	return api.ApplicationCapabilities{NativeFiles: true, WorkerExecution: true, ScheduledActivation: true}
}
func (s *Session) ConfigureBotTools(c *api.ToolConnection) error {
	s.step.Lock()
	defer s.step.Unlock()
	if c == nil {
		return errors.New("应用工具绑定无效或已固定")
	}
	profile := wire.SessionProfile{Version: residentVersion, Execution: s.executionMode}
	if c.RuntimeVersion != "" {
		profile.Version += "/" + c.RuntimeVersion
	}
	// The native host already restored its user environment once. Select public
	// inheritance/non-login semantics without persisting a copy of environment
	// values or treating the Notebook CWD as HOME. Workers use the same Core defaults.
	if s.executionMode == "workspace-write" {
		profile.ExecutionConfig = &wire.ExecutionConfig{
			Environment: &wire.EnvironmentConfig{Inherit: pointer(true)},
			Shell:       &wire.ShellConfig{Login: pointer(false)},
		}
	}
	if c.NotebookDirectory != "" {
		profile.Workspace = &wire.SessionWorkspace{Cwd: &c.NotebookDirectory}
		profile.Inherit = &wire.SessionInheritance{CwdInstructions: pointer(true)}
	}
	profile.Permissions = &wire.SessionPermissions{Mode: pointer("workspace-write"), ApprovalMode: pointer("manual")}
	// Core discovers project MCP from the Session CWD under native workspace
	// trust. Only Bot-managed packages belong in the explicit profile.
	profile.McpServers, profile.SkillRoots, _ = corePlugins(c.Plugins, c.Command, c.BuiltinSkillRoots)
	residentMCP := c.PublishCaelisMCP != nil && !s.retainedWorkers
	if residentMCP {
		if c.Command == "" {
			return errors.New("Bot resident MCP executable is unavailable")
		}
		path, err := c.PublishCaelisMCP(c.NotebookDirectory)
		if err != nil {
			return err
		}
		profile.McpServers = append(profile.McpServers, wire.SessionMCPServer{
			Name: privateBotService, Transport: "stdio", Command: pointer(c.Command),
			Args: append(slices.Clone(c.Args), path), WorkDir: pointer(c.NotebookDirectory),
		})
	}
	skillDirs, err := notebookSkillDirs(c.NotebookDirectory)
	if err != nil {
		return err
	}
	if c.NotebookDirectory != "" {
		if err := botworkspace.SyncSkillLinks(c.NotebookDirectory, nil, c.Plugins.SkillRoots); err != nil {
			return err
		}
	}
	profile.SkillDirs = skillDirs
	s.mu.Lock()
	s.tools = c.Clone()
	s.profile = profile
	s.mu.Unlock()
	return nil
}

func (s *Session) createResident(ctx context.Context, operation string, profile wire.SessionProfile) (wire.CommandResult, error) {
	// Renewals can start from a previous Session's public profile. Keep its
	// server declarations, but never carry consent across Session identities.
	profile.McpServers = slices.Clone(profile.McpServers)
	for i := range profile.McpServers {
		profile.McpServers[i].SourceConsents = nil
	}
	return s.command(ctx, operation, "/sessions", wire.CreateSessionRequest{OperationId: &operation, Profile: &profile})
}

func (s *Session) checkCapabilityAssembly(info wire.ServerInfo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (len(s.profile.McpServers) > 0 || len(s.profile.SkillRoots) > 0 || len(s.profile.SkillDirs) > 0) && !slices.Contains(info.Capabilities, atomicCapabilities) {
		return errors.New("Bot plugins require Caelis session-atomic-capabilities-v1")
	}
	return nil
}
func (s *Session) ensureSession(ctx context.Context, host *client, selection ...api.WorkExecutionSettings) error {
	s.mu.Lock()
	b := s.state.Session
	op := s.state.CreateID
	_, recordedCreate := s.state.Operations[op]
	c := s.client
	principal := s.state.PrincipalID
	s.mu.Unlock()
	if b.SessionId == "" {
		// Profile bytes are immutable. A restarted pending create must use the saved
		// journal and recover its operation, never regenerate a changed profile.
		if op != "" && recordedCreate {
			if e := s.recoverOperations(ctx); e != nil {
				return e
			}
			s.mu.Lock()
			j := s.state.Operations[op]
			s.mu.Unlock()
			if !succeeded(wire.Outcome(j.Outcome)) || j.Resource == "" {
				return errors.New("Caelis 对话创建结果未确认，已保留原请求")
			}
			b.SessionId = j.Resource
		} else {
			profile := s.profile
			profile.Model = s.execution.Model
			profile.ReasoningEffort = &s.execution.Effort
			profile.ServiceTier = &s.execution.ServiceTier
			if host.checkResidentModel(profile.Model) != nil && len(selection) != 0 {
				model := selection[0]
				profile.Model, profile.ReasoningEffort, profile.ServiceTier = model.Model, &model.Effort, &model.ServiceTier
			}
			if profile.Model == "" {
				models, e := setupCatalog(ctx, host, "model")
				if e != nil {
					return e
				}
				for _, m := range models {
					if m.Current && !m.NoAuth && host.checkResidentModel(m.Value) == nil {
						profile.Model = m.Value
						break
					}
				}
				if profile.Model == "" {
					for _, m := range models {
						if !m.NoAuth && host.checkResidentModel(m.Value) == nil {
							profile.Model = m.Value
							break
						}
					}
				}
			}
			if profile.Model == "" {
				return errors.New("请先连接并选择一个 Caelis 模型")
			}
			if err := host.checkResidentModel(profile.Model); err != nil {
				return err
			}
			if host.residentACP {
				profile.ExecutionConfig = nil
			}
			s.configureApproval(&profile)
			profile.ToolSets = s.residentToolSets()
			// Persist identity before dispatch, independently of Host generations.
			if op == "" {
				op = "create-" + rand.Text()
			}
			s.mu.Lock()
			s.state.CreateID = op
			// Freeze the revision with the original creation intent. A later
			// selection must not be attributed to a recovered create.
			if s.tools != nil {
				s.state.AppliedPluginRevision = s.tools.Plugins.ExplicitRevision
			}
			s.mu.Unlock()
			out, e := s.createResident(ctx, op, profile)
			if e != nil {
				s.mu.Lock()
				if _, persisted := s.state.Operations[op]; !persisted {
					s.state.CreateID = ""
				}
				s.mu.Unlock()
				return e
			}
			if !succeeded(out.Outcome) || (value(out.SessionId) == "" && (out.Resource == nil || value(out.Resource.Ref) == "")) {
				return errors.New("Caelis 尚未确认对话创建")
			}
			b.SessionId = value(out.SessionId)
			if b.SessionId == "" {
				b.SessionId = value(out.Resource.Ref)
			}
		}
	}
	sid := b.SessionId
	var observed wire.SessionBinding
	readErr := c.json(ctx, "GET", "/sessions/"+idPath(sid)+"/profile", nil, &observed, "", "")
	var missing *remoteError
	gone := errors.As(readErr, &missing) && missing.Status == 404 && missing.Code == string(wire.ErrorCodeNotFound)
	archived := readErr == nil && observed.SessionId == sid && observed.PrincipalId == principal && observed.Archived && observed.Profile.Execution == s.executionMode
	if (gone || archived) && !s.retainedWorkers && b.PrincipalId == principal && b.Profile.Execution == s.executionMode {
		// Discovery already matched the saved Store and principal. Only a
		// previously bound resident can be replaced, never an initial create.
		var err error
		observed, err = s.rebuildResident(ctx, host, b)
		if err != nil {
			return err
		}
		sid = observed.SessionId
	} else if readErr != nil {
		return readErr
	}
	b = observed
	if b.SessionId != sid || b.PrincipalId != principal || b.Archived || b.Profile.Execution != s.executionMode {
		return errors.New("Caelis 对话绑定不匹配或已归档")
	}
	s.mu.Lock()
	s.state.Session = b
	e := s.saveLocked()
	s.mu.Unlock()
	if e != nil {
		return e
	}
	if s.retainedWorkers {
		return nil
	}
	desired, e := s.configuration(ctx, b.SessionId)
	if e != nil {
		return e
	}
	modelErr := host.checkResidentModel(desired.Profile.Model)
	if modelErr != nil && len(selection) == 0 {
		return modelErr
	}
	if e = s.checkReviewer(ctx, b); e != nil {
		return e
	}
	if modelErr != nil {
		if e := s.recoverConfigurations(ctx); e != nil {
			return e
		}
		desired, e = s.configuration(ctx, b.SessionId)
		if e != nil {
			return e
		}
		if !configuredResidentModel(desired, selection[0]) {
			if e := s.updateResidentModel(ctx, desired, selection[0]); e != nil {
				return e
			}
			desired, e = s.configuration(ctx, b.SessionId)
			if e != nil {
				return e
			}
			if !configuredResidentModel(desired, selection[0]) {
				return errors.New("Caelis 未应用所选模型")
			}
		}
	}
	// Capability changes are submitted by explicit plugin/Skill operations or
	// included while creating a new Session. Reconnecting and changing the
	// resident model must never reconcile the local capability fingerprint by
	// issuing an implicit rebind. In particular, a retired model on the Host
	// must not block a valid model replacement with an unrelated mutation.
	s.mu.Lock()
	pendingConfiguration := s.configurationRecoveryPendingLocked()
	s.mu.Unlock()
	if pendingConfiguration && s.tools != nil && s.tools.PublishCaelisMCP != nil {
		if err := s.recoverConfigurations(ctx); err != nil {
			return err
		}
		desired, e = s.configuration(ctx, b.SessionId)
		if e != nil {
			return e
		}
	}
	// Legacy callback-catalog Sessions still require retiring the active Turn
	// and replacing the stored catalog with the native Bot MCP profile when
	// reopened. Ordinary reconnects and model switches never implicitly rebind
	// modern Sessions.
	if len(desired.Profile.Tools) != 0 && s.tools != nil && s.tools.PublishCaelisMCP != nil {
		if err := checkResidentMCP(desired.Profile.McpServers, s.profile.McpServers); err != nil {
			return err
		}
		if err := s.retireCallbackTurn(ctx, b.SessionId, c); err != nil {
			return err
		}
		profile := s.profile
		patch := map[string]any{"mcp_servers": profile.McpServers, "skill_roots": profile.SkillRoots, "skill_dirs": profile.SkillDirs}
		clearLegacyCatalog(patch, desired.Profile)
		s.applyResidentToolSets(patch)
		// Operation IDs share the Host principal namespace. Include the Session
		// and the exact structured intent; never rewrite retained receipt IDs.
		intent, err := json.Marshal(struct {
			SessionID string         `json:"session_id"`
			Revision  string         `json:"revision"`
			Patch     map[string]any `json:"patch"`
		}{b.SessionId, string(desired.Revision), patch})
		if err != nil {
			return err
		}
		if _, err := s.updateConfiguration(ctx, b.SessionId, "rebind-"+digest(intent), string(desired.Revision), patch); err != nil {
			return err
		}
	}
	return nil
}

// Only historical stored catalogs need retirement. Their receipts remain intact.
func clearLegacyCatalog(patch map[string]any, current *wire.SessionProfile) {
	if len(current.Tools) != 0 {
		patch["tools"] = []wire.SessionToolDefinition{}
	}
}

func (s *Session) retireCallbackTurn(ctx context.Context, sid string, c *client) error {
	path := "/sessions/" + idPath(sid)
	var head wire.SessionState
	if err := c.json(ctx, "GET", path+"/state", nil, &head, "", ""); err != nil {
		return err
	}
	if head.SessionId != sid {
		return errors.New("旧会话升级目标不匹配")
	}
	if !value(head.Run.Active) {
		return nil
	}
	target := wire.TurnTarget{HandleId: value(head.Run.HandleId), RunId: value(head.Run.RunId), TurnId: value(head.Run.TurnId)}
	if target.TurnId == "" {
		return errors.New("旧会话尚未确认运行目标")
	}
	raw, err := json.Marshal(target)
	if err != nil {
		return err
	}
	op := "retire-callback-turn-" + digest([]byte(sid+"\x00"+string(raw)))
	receipt, err := s.command(ctx, op, path+"/cancel", wire.CancelRequest{OperationId: &op, SessionId: &sid, Target: target})
	if err != nil {
		return err
	}
	if !succeeded(receipt.Outcome) {
		// The original Turn may have finished between the read and cancel.
		var latest wire.SessionState
		if err := c.json(ctx, "GET", path+"/state", nil, &latest, "", ""); err != nil {
			return err
		}
		if latest.SessionId != sid || value(latest.Run.Active) {
			return errors.New("旧会话升级尚未确认")
		}
	}
	return nil
}

func (s *Session) SubmitSystem(ctx context.Context, message api.SystemMessage) (api.Receipt, error) {
	if !message.Valid() {
		return api.Receipt{ID: message.ID, Outcome: "rejected"}, errors.New("invalid system message")
	}
	in := message.NativeInput()
	s.mu.Lock()
	original, exists := s.state.Operations[message.ID]
	prefix := s.state.ContextInputs[message.ID]
	s.mu.Unlock()
	if exists {
		if !original.hostNotice() && !original.Scheduled ||
			original.SystemSource != "" && original.SystemSource != message.Source ||
			original.SystemFingerprint != "" && original.SystemFingerprint != in.SystemFingerprint {
			return api.Receipt{ID: message.ID, Outcome: "rejected", Message: "同一标识不能用于不同消息"}, nil
		}
		// A retained native intent may predate the shared marker. Inspect its
		// original bytes without rewriting, relabelling, or re-posting that intent.
		var prompt wire.PromptRequest
		if original.SystemFingerprint == "" && message.LegacyBody() && len(original.Body) != 0 {
			if json.Unmarshal(original.Body, &prompt) != nil || prompt.Input == nil || prefix < 0 || prefix > len(*prompt.Input) {
				return api.Receipt{ID: message.ID, Outcome: "unknown"}, errors.New("original system input unavailable")
			}
			body := (*prompt.Input)[prefix:]
			if body != in.Text && body != message.Text {
				return api.Receipt{ID: message.ID, Outcome: "rejected", Message: "同一标识不能用于不同消息"}, nil
			}
		}
		return api.Receipt{ID: message.ID, Outcome: productOutcome(wire.Outcome(original.Outcome))}, nil
	}
	// Scheduled is presentation only. Only arrangements use existing grants.
	if message.Source == api.SystemReminder || message.Source == api.SystemCallback {
		return s.submitScheduledSystem(ctx, in, message.Grants)
	}
	return s.submit(ctx, in, nil, "external_material")
}

var _ api.WorkRuntime = (*Session)(nil)
var _ api.SystemDelivery = (*Session)(nil)

// This recovery is independent of the calendar. Never rebuild on a bare HTTP
// status, a mismatched owner, a temporary read failure or a missing operation.
func (s *Session) rebuildResident(ctx context.Context, host *client, old wire.SessionBinding) (wire.SessionBinding, error) {
	var next wire.SessionBinding
	source := old.SessionId
	op := "restore-" + digest([]byte(source))
	s.mu.Lock()
	if s.state.Session.SessionId != source || !s.renewalReadyLocked(source, op) {
		s.mu.Unlock()
		return next, api.ErrConversationRenewalDeferred
	}
	profile := old.Profile
	if cfg := s.state.Configurations[source]; cfg.SessionId == source && cfg.Profile != nil {
		profile = *cfg.Profile
	}
	grants := clone(s.state.Grants)
	inherit := clone(s.profile.Inherit)
	j, exists := s.state.Operations[op]
	s.mu.Unlock()
	if !exists {
		if profile.Model == "" || profile.Execution != s.executionMode || host.checkResidentModel(profile.Model) != nil {
			return next, api.ErrConversationRenewalRejected
		}
		servers, err := withResidentMCP(profile.McpServers, s.profile.McpServers)
		if err != nil {
			return next, err
		}
		profile.McpServers = servers
		if inherit != nil {
			profile.Inherit = inherit
		}
		profile.Tools, profile.ToolsVersion = nil, nil
		profile.ToolSets = s.residentToolSets()
		s.configureApproval(&profile)
		if _, err := s.createResident(ctx, op, profile); err != nil {
			return next, err
		}
	} else if j.Outcome == "unknown" {
		if err := s.recoverOperation(ctx, op); err != nil {
			return next, err
		}
	}
	s.mu.Lock()
	j = s.state.Operations[op]
	s.mu.Unlock()
	sid := j.Resource
	if j.Path != "/sessions" || !succeeded(wire.Outcome(j.Outcome)) || sid == "" || sid == source {
		return next, api.ErrConversationRenewalUnknown
	}
	if err := host.json(ctx, "GET", "/sessions/"+idPath(sid)+"/profile", nil, &next, "", ""); err != nil {
		return next, err
	}
	if next.SessionId != sid || next.PrincipalId != old.PrincipalId || next.Archived || next.Profile.Execution != s.executionMode {
		return next, api.ErrConversationRenewalRejected
	}
	if err := s.checkReviewer(ctx, next); err != nil {
		return next, err
	}
	var state wire.SessionState
	if err := host.json(ctx, "GET", "/sessions/"+idPath(sid)+"/state", nil, &state, "", ""); err != nil {
		return next, err
	}
	if state.SessionId != sid || nativeRunActive(state) || state.Approval.Active != nil {
		return next, api.ErrConversationRenewalDeferred
	}
	if err := s.reattachGrants(ctx, sid, grants); err != nil {
		return next, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != host || s.state.Session.SessionId != source || !s.renewalReadyLocked(source, op) || slices.Contains(s.state.PastSessions, sid) {
		return next, api.ErrConversationRenewalDeferred
	}
	return next, s.adoptResidentLocked(source, op, next, state, grants)
}
