package drivers

import (
	"context"
	"errors"
	"time"
)

// Constants representing the kinds of catalog objects.
type ObjectType int

const (
	ObjectTypeUnspecified ObjectType = 0
	ObjectTypeTable       ObjectType = 1
	ObjectTypeSource      ObjectType = 2
	ObjectTypeModel       ObjectType = 3
	ObjectTypeMetricsView ObjectType = 4
)

// ErrInconsistentControllerVersion is returned from Controller when an unexpected controller version is observed in the DB.
// An unexpected controller version will only be observed if multiple controllers are running simultanesouly (split brain).
var ErrInconsistentControllerVersion = errors.New("controller: inconsistent version")

// ErrResourceNotFound is returned from catalog functions when a referenced resource does not exist.
var ErrResourceNotFound = errors.New("controller: resource not found")

// ErrResourceAlreadyExists is returned from catalog functions when attempting to create a resource that already exists.
var ErrResourceAlreadyExists = errors.New("controller: resource already exists")

// CatalogStore is implemented by drivers capable of storing catalog info for a specific instance.
// Implementations should treat resource kinds as case sensitive, but resource names as case insensitive.
type CatalogStore interface {
	NextControllerVersion(ctx context.Context) (int64, error)
	CheckControllerVersion(ctx context.Context, v int64) error

	FindResources(ctx context.Context) ([]Resource, error)
	CreateResource(ctx context.Context, v int64, r Resource) error
	UpdateResource(ctx context.Context, v int64, r Resource) error
	DeleteResource(ctx context.Context, v int64, k, n string) error
	DeleteResources(ctx context.Context) error

	FindModelPartitions(ctx context.Context, opts *FindModelPartitionsOptions) ([]ModelPartition, error)
	FindModelPartitionsByKeys(ctx context.Context, modelID string, keys []string) ([]ModelPartition, error)
	CheckModelPartitionsHaveErrors(ctx context.Context, modelID string) (bool, error)
	InsertModelPartition(ctx context.Context, modelID string, partition ModelPartition) error
	UpdateModelPartition(ctx context.Context, modelID string, partition ModelPartition) error
	UpdateModelPartitionsTriggered(ctx context.Context, modelID string, wherePartitionKeyIn []string, whereErrored, whereSkipped bool) error
	UpdateModelPartitionsExecuted(ctx context.Context, modelID string, keys []string) error
	UpdateModelPartitionsSkipped(ctx context.Context, modelID string, wherePartitionKeyIn []string, wherePending, whereErrored bool) error
	DeleteModelPartitions(ctx context.Context, modelID string) error

	FindInstanceHealth(ctx context.Context, instanceID string) (*InstanceHealth, error)
	UpsertInstanceHealth(ctx context.Context, h *InstanceHealth) error

	FindAISessions(ctx context.Context, ownerID string, userAgentPattern string) ([]*AISession, error)
	FindAISession(ctx context.Context, sessionID string) (*AISession, error)
	InsertAISession(ctx context.Context, s *AISession) error
	// UpdateAISession returns ErrNotFound if the session does not exist.
	UpdateAISession(ctx context.Context, s *AISession) error
	DeleteAISession(ctx context.Context, sessionID string) error
	FindAIMessages(ctx context.Context, sessionID string) ([]*AIMessage, error)
	// InsertAIMessage returns ErrNotFound if the message's session does not exist.
	InsertAIMessage(ctx context.Context, m *AIMessage) error

	FindAIMemories(ctx context.Context, ownerID string) ([]*AIMemory, error)
	FindAIMemory(ctx context.Context, id int64) (*AIMemory, error)
	// InsertAIMemory stores a new memory and sets its ID.
	InsertAIMemory(ctx context.Context, m *AIMemory) error
	UpdateAIMemory(ctx context.Context, m *AIMemory) error
	DeleteAIMemory(ctx context.Context, id int64) error
	// FindAIMemorySettings returns ErrNotFound when the owner has never changed their settings.
	FindAIMemorySettings(ctx context.Context, ownerID string) (*AIMemorySettings, error)
	UpsertAIMemorySettings(ctx context.Context, s *AIMemorySettings) error
}

// Resource is an entry in a catalog store
type Resource struct {
	Kind string
	Name string
	Data []byte
}

// ModelPartition represents a single executable unit of a model.
// Partitions are an advanced feature that enables splitting and parallelizing execution of a model.
type ModelPartition struct {
	// Key is a unique identifier for the partition. It should be a hash of DataJSON.
	Key string
	// DataJSON is the serialized parameters of the partition.
	DataJSON []byte
	// Index is used to order the execution of partitions.
	// Since it's just a guide and execution order usually is not critical,
	// it's okay if it's not unique or not always correct (e.g. for incrementally computed partitions).
	Index int
	// Watermark represents the time when the underlying data that the partition references was last updated.
	// If a partition's watermark advances, we automatically schedule it for re-execution.
	Watermark *time.Time
	// ExecutedOn is the time when the partition was last executed. If it is nil, the partition is considered pending.
	ExecutedOn *time.Time
	// Error is the last error that occurred when executing the partition.
	Error string
	// Elapsed is the duration of the last execution of the partition.
	Elapsed time.Duration
	// Skipped indicates the partition has been explicitly marked to be skipped.
	// Skipped partitions are excluded from execution and from the model's error state until they are explicitly triggered.
	Skipped bool
}

// FindModelPartitionsOptions is used to filter model partitions.
type FindModelPartitionsOptions struct {
	ModelID          string
	Limit            int
	WherePending     bool
	WhereErrored     bool
	WhereSuccessful  bool
	WhereSkipped     bool
	BeforeExecutedOn time.Time
	AfterKey         string
}

// InstanceHealth represents the health of an instance.
type InstanceHealth struct {
	InstanceID string    `db:"instance_id"`
	HealthJSON []byte    `db:"health_json"`
	UpdatedOn  time.Time `db:"updated_on"`
}

// AISession represents a session of AI interaction, such as a chat or MCP connection.
type AISession struct {
	ID                   string `db:"id"`
	InstanceID           string `db:"instance_id"`
	OwnerID              string `db:"owner_id"`
	Title                string `db:"title"`
	UserAgent            string `db:"user_agent"`
	SharedUntilMessageID string `db:"shared_until_message_id"`
	ForkedFromSessionID  string `db:"forked_from_session_id"`
	// Model and Effort are the model and effort chosen for the conversation. Empty values mean the AI connector's defaults.
	Model     string    `db:"model"`
	Effort    string    `db:"effort"`
	CreatedOn time.Time `db:"created_on"`
	UpdatedOn time.Time `db:"updated_on"`
}

// AIMessage represents a message in an AISession.
type AIMessage struct {
	ID          string    `db:"id"`
	ParentID    string    `db:"parent_id"`
	SessionID   string    `db:"session_id"`
	CreatedOn   time.Time `db:"created_on"`
	UpdatedOn   time.Time `db:"updated_on"`
	Index       int       `db:"index"`
	Role        string    `db:"role"`
	Type        string    `db:"type"`
	Tool        string    `db:"tool"`
	ContentType string    `db:"content_type"`
	Content     string    `db:"content"`
}

// AIMemory is a short fact or preference the AI has learned about a user in an instance.
// It is scoped to (instance, owner) and is injected into the AI's prompts in later sessions.
type AIMemory struct {
	// ID is assigned by the store on insert. It is a small integer rather than a UUID because the AI copies it from its prompt into update_memory calls.
	ID         int64  `db:"id"`
	InstanceID string `db:"instance_id"`
	OwnerID    string `db:"owner_id"`
	// Agent is the name of the agent the memory applies to: the agent that learned it, or the one the user chose when adding it themselves.
	// It is empty when the memory applies to every agent.
	Agent   string `db:"agent"`
	Content string `db:"content"`
	// SourceSessionID is the session the memory was learned in. It is empty for memories the user added themselves.
	SourceSessionID string    `db:"source_session_id"`
	CreatedOn       time.Time `db:"created_on"`
	UpdatedOn       time.Time `db:"updated_on"`
}

// AIMemorySettings holds a user's memory settings for an instance.
type AIMemorySettings struct {
	InstanceID string    `db:"instance_id"`
	OwnerID    string    `db:"owner_id"`
	Enabled    bool      `db:"enabled"` // when false, existing memories are neither used nor updated, but the user can still manage them
	UpdatedOn  time.Time `db:"updated_on"`
}
