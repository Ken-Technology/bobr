// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Snapshot is every live object of one project, as the gateway holds it in memory.
type Snapshot struct {
	Project      string
	LastChangeID int64
	Settings     SettingsSpec
	Vendors      map[string]VendorSpec
	Models       map[string]ModelSpec
	ModelVersion map[string]int64
	Groups       map[string]GroupSpec
	Operations   map[string]OperationSpec
	Overrides    []OverrideSpec
}

// PutObject is one write to the registry: a create, an update or a delete.
type PutObject struct {
	Project         string
	Kind            Kind
	Name            string
	Spec            json.RawMessage
	Delete          bool
	Reason          string
	Actor           string
	ActorKind       string
	OnBehalfOf      string
	ExpectedVersion *int64 // nil means do not check
	RevertOf        *int64
}

var (
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrNoChange        = errors.New("no change") // the new spec equals the stored one
)

// Store is bobr's database.
type Store interface {
	CreateProject(ctx context.Context, name string) error
	ListProjects(ctx context.Context) ([]string, error)

	GetObject(ctx context.Context, project string, kind Kind, name string) (*Object, error)
	ListObjects(ctx context.Context, project string, kind Kind) ([]Object, error)
	// Put writes the object and its change row in one transaction.
	Put(ctx context.Context, in PutObject) (*Object, *Change, error)
	GetChange(ctx context.Context, project string, id int64) (*Change, error)
	ListChanges(ctx context.Context, project string, kind Kind, name string, limit int) ([]Change, error)
	LastChangeID(ctx context.Context, project string) (int64, error)
	LoadSnapshot(ctx context.Context, project string) (*Snapshot, error)

	CreateKey(ctx context.Context, key APIKey, sha256Hex string) error
	FindKey(ctx context.Context, sha256Hex string) (*APIKey, error)
	ListKeys(ctx context.Context, project string) ([]APIKey, error)
	RevokeKey(ctx context.Context, project, id string) error

	PutSecret(ctx context.Context, project, name string, ciphertext []byte) error
	GetSecret(ctx context.Context, project, name string) ([]byte, error)

	InsertCalls(ctx context.Context, rows []CallRow) error
	GetCall(ctx context.Context, project, id string) (*CallRow, error)
	ListCalls(ctx context.Context, project string, f CallFilter) (rows []CallRow, nextCursor string, err error)

	PutCapture(ctx context.Context, c Capture, ciphertextRequest, ciphertextResponse []byte) error
	GetCapture(ctx context.Context, project, callID string) (ciphertextRequest, ciphertextResponse []byte, err error)
	DeleteExpiredCaptures(ctx context.Context, now time.Time) (int64, error)
}

// Registry hands the call path the current snapshot of a project.
type Registry interface {
	Snapshot(project string) (*Snapshot, error)
}

// ResolveInput is what a call says about itself before resolution.
type ResolveInput struct {
	Project        string
	Operation      string // "" means the caller named none
	RequestedModel string // the model in the request body, used when the operation is unknown
	Type           OperationType
	Tenant         string
	Entity         string
	UnitKey        string
}

// Resolved is the one config a call runs with.
// GET /admin/v1/resolve returns it as JSON.
type Resolved struct {
	Operation    string        `json:"operation"`
	Group        string        `json:"group"`
	Variant      string        `json:"variant"`
	Type         OperationType `json:"type"`
	Sensitive    bool          `json:"sensitive"`
	Settings     Settings      `json:"settings"`
	ModelName    string        `json:"model_name"`
	ModelVersion int64         `json:"model_version"`
	Model        ModelSpec     `json:"model"`
	ConfigHash   string        `json:"config_hash"`
}

// Resolver turns a call's input and a snapshot into the config the call runs with.
type Resolver interface {
	Resolve(ctx context.Context, snap *Snapshot, in ResolveInput) (*Resolved, error)
}

// Target is one vendor a request can be sent to.
type Target struct {
	Vendor      string
	Adapter     string
	BaseURL     string
	APIKey      string
	Headers     map[string]string
	VendorModel string
	ServiceTier string
	Route       RouteVendor
	Tier        int // 0-based
}

// VendorError is the only error type an adapter returns for a vendor failure.
type VendorError struct {
	Kind       ErrorKind
	HTTPStatus int
	RetryAfter time.Duration
	Message    string // the vendor's message, never the request text
}

func (e *VendorError) Error() string {
	s := "vendor error: " + string(e.Kind)
	if e.HTTPStatus != 0 {
		s += fmt.Sprintf(" (HTTP %d)", e.HTTPStatus)
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	return s
}

// Stream is a streamed chat response.
type Stream interface {
	// Next returns io.EOF after the last chunk.
	Next(ctx context.Context) (*Chunk, error)
	Close() error
}

// Adapter speaks one vendor API format over HTTP.
type Adapter interface {
	Name() string // "openai" | "anthropic"
	Chat(ctx context.Context, t Target, req *Request) (*Response, error)
	ChatStream(ctx context.Context, t Target, req *Request) (Stream, error)
	Embed(ctx context.Context, t Target, req *EmbedRequest) (*EmbedResponse, error)
	Rerank(ctx context.Context, t Target, req *RerankRequest) (*RerankResponse, error)
}

// ErrUnsupported is returned by an adapter method the vendor format has no equivalent for.
var ErrUnsupported = errors.New("unsupported by this adapter")

// Attempt is what happened with one target.
type Attempt struct {
	Target     Target
	StartedAt  time.Time
	Latency    time.Duration
	TTFT       time.Duration
	Err        *VendorError // nil on success
	Usage      Usage
	HTTPStatus int
}

// Send performs one attempt. The route engine calls it once per target it tries.
type Send func(ctx context.Context, t Target) (Attempt, error)

// Router runs a call across the tiers of its model's route.
type Router interface {
	// Do tries targets in route order until one succeeds or the rules say stop.
	// It calls onAttempt after every attempt, including failed ones.
	Do(ctx context.Context, snap *Snapshot, r *Resolved, send Send, onAttempt func(Attempt)) error
}

// Gate decides whether a target may be tried now: circuit breaker and limits.
type Gate interface {
	// Allow returns ok=false with the reason (ErrCircuitOpen or ErrLimited) when the target must be skipped.
	// When ok is true the caller must call done exactly once with the attempt's outcome.
	Allow(t Target) (done func(err *VendorError), ok bool, reason ErrorKind)
}

// ThinkingMapper maps the thinking level a call asks for onto the levels a model accepts.
type ThinkingMapper interface {
	// Map returns the level to send for the level asked. It never returns ThinkingNone unless asked is ThinkingNone and caps allow it.
	Map(caps Capabilities, asked ThinkingLevel) (sent ThinkingLevel)
}

// Pricer computes the cost of one attempt.
type Pricer interface {
	Cost(model ModelSpec, rv RouteVendor, u Usage) (usd float64, source CostSource)
}

// Ledger records rows without blocking the call.
type Ledger interface {
	Record(row CallRow)
	Close(ctx context.Context) error // flushes
}

// Capturer stores the request and response text of calls.
type Capturer interface {
	// Capture stores the texts unless sensitive is true or capture is off for the call.
	Capture(ctx context.Context, row CallRow, request, response []byte)
}

// SecretBox encrypts secrets and captures at rest.
type SecretBox interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(ciphertext []byte) ([]byte, error)
}

// Clock tells the time. Tests use a fake one.
type Clock interface {
	Now() time.Time
}

// Principal is who is making an admin or call request.
// GET /admin/v1/me returns it as JSON.
type Principal struct {
	Project string   `json:"project"`
	Name    string   `json:"name"` // key name or user email
	Kind    string   `json:"kind"` // "key" | "user"
	Role    Role4Key `json:"role"`
}
