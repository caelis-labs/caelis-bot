package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// TaskFileReference is either an artifact of an owned Worker or an explicitly
// selected upload/artifact of A's resident conversation (empty TaskID). No remote path.
type TaskFileReference struct {
	TaskID string `json:"taskId,omitempty"`
	ID     string `json:"id"`
}
type TaskFileReader interface {
	ReadTaskFile(context.Context, string, string) (WorkFileContent, error)
}

// A checked local copy is file data, never an execution receipt. Path is host
// only; the Agent tool explicitly supplies it for native file-reading tools.
type TaskFileCopy struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"mediaType"`
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	Cached    bool   `json:"cached"`
	FetchedAt int64  `json:"fetchedAt"`
	Path      string `json:"-"`
}
type TaskFileMaterializer interface {
	MaterializeTaskFile(context.Context, string, string, bool) (TaskFileCopy, error)
}
type TaskObserver interface {
	ObserveTask(context.Context, string) (WorkObservation, error)
}

func TaskArtifactID(task, id string) string {
	b, _ := json.Marshal(TaskFileReference{task, id})
	return "task-file:" + base64.RawURLEncoding.EncodeToString(b)
}
func ParseTaskArtifactID(id string) (TaskFileReference, bool) {
	if !strings.HasPrefix(id, "task-file:") {
		return TaskFileReference{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "task-file:"))
	var out TaskFileReference
	if err != nil || json.Unmarshal(b, &out) != nil || out.TaskID == "" || out.ID == "" {
		return TaskFileReference{}, false
	}
	return out, true
}

type TaskOperationReader interface {
	ReconcileTaskRequest(context.Context, string, string) (WorkOperation, error)
}

// WorkerApprovalStatus never contains a destination, native action, or
// decision choices. A user can open an original website without deciding it.
type WorkerApprovalStatus struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	URLChallenge bool   `json:"urlChallenge,omitempty"`
}

// WorkerTaskObservation is the renderer-safe output view. Native owner facts,
// complete pending requests and async reply identities stay in the host ports.
type WorkerTaskObservation struct {
	Task            Task                   `json:"task"`
	Items           []Item                 `json:"items"`
	Revision        string                 `json:"revision"`
	ActiveTurnKey   string                 `json:"activeTurnKey,omitempty"`
	Approvals       []WorkerApprovalStatus `json:"approvals,omitempty"`
	Questions       []QuestionCard         `json:"questions,omitempty"`
	CanContinue     bool                   `json:"canContinue,omitempty"`
	SteerToken      string                 `json:"steerToken,omitempty"`
	StopToken       string                 `json:"stopToken,omitempty"`
	PendingFollowup string                 `json:"pendingFollowup,omitempty"`
	FollowupReceipt *Receipt               `json:"followupReceipt,omitempty"`
}

// WorkerTaskChanges carries the original bounded window's order and only the
// projected rows whose content differs from the browser's last read.
type WorkerTaskChanges struct {
	Observation WorkerTaskObservation `json:"observation"`
	Rows        []WorkerTaskRow       `json:"rows"`
}

type WorkerTaskRow struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type WorkerTaskViewer interface {
	ListTasks() []Task
	ReadTaskConversation(context.Context, string) (TaskConversation, error)
	ObserveTask(context.Context, string) (WorkObservation, error)
}
