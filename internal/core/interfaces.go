// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	ModelAliases map[string]string // each model alias, lower-cased, to its model; IndexModelAliases builds it
	Groups       map[string]GroupSpec
	Operations   map[string]OperationSpec
	Overrides    []OverrideSpec
	Experiments  map[string]ExperimentSpec // by name
	running      map[string]string         // the experiment in force by operation, once IndexRunning built it

	Families       map[string]FamilySpec        // the project's families, by name
	FamilyVersion  map[string]int64             // each family object's version, for a write that expects it
	CatalogSources map[string]CatalogSourceSpec // the project's catalog_source objects; only the catalog admin project's count

	Budgets map[string]BudgetSpec // live budgets by name, with defaults

	RateLimits map[string]RateLimitSpec // rate limits: live rate limits by name, with defaults

	FormerNames FormerNames // each former name of the project's objects, by kind; nil when none

	// tenancy: the live tenant keys and the stored picks, so a call reads neither from the database. The one read is
	// the tenant key check's: whether each key a call would run on is still live (Store.TenantKeyStates).
	TenantKeys   map[string]TenantKey // live tenant keys by id, Sealed included
	TenantKeyIDs map[string]string    // tenant + "\x00" + vendor to the id of its live key
	Picks        map[string]Pick      // stored picks by PickKey

	// Secrets holds the project's secrets, still sealed, by name. The call
	// path opens a vendor's key from here, so a call reads no secret from the
	// database.
	Secrets map[string][]byte
	// Keys holds the project's API keys that are not revoked, by the lowercase
	// hex SHA-256 of the key. The key check reads them from memory.
	Keys map[string]APIKey
	// Skipped names each stored object this binary cannot decode, such as one
	// a newer version wrote, as "<kind> <name>: <error>", sorted by kind and
	// name. The snapshot leaves it out, so the rest of the project still loads.
	Skipped []string
	// SkippedNames holds the names of the objects in Skipped, by kind, sorted.
	// The resolver fails closed on them: it refuses a call to a skipped
	// operation, and while a group, override or settings object is skipped it
	// treats every call of the project as sensitive, as the skipped object may
	// have turned capture off.
	SkippedNames map[Kind][]string
	// SkippedPrivacy is the privacy requirement of each skipped group,
	// override and settings object, read leniently (ReadSkippedPrivacy). The
	// resolver narrows each call one reaches with it, and the tenancy wrapper
	// refuses such a call when the requirement could not be read.
	SkippedPrivacy []SkippedPrivacy

	// Prompts holds the expanded prompts the call path may use, keyed by PromptKey: every held version under
	// "name@vN", and each label (and "latest") under "name@label", pointing at its version's entry. Held:
	// every labelled version, the newest version, every version a binding or an include pins. Nil in the
	// store's own snapshot; the prompt store wrapper fills it.
	Prompts      map[string]*ResolvedPrompt
	PromptLatest map[string]int64            // the newest version of each live prompt
	PromptLabels map[string]map[string]int64 // each live prompt's labels
}

// Prompt returns a copy of the snapshot's prompt for ref, with Label set to the label asked ("production"
// for an empty label, "" for a pinned version), or nil when the snapshot does not hold it.
func (s *Snapshot) Prompt(ref PromptRef) *ResolvedPrompt {
	rp := s.Prompts[PromptKey(ref)]
	if rp == nil {
		return nil
	}
	out := *rp
	out.Label = ""
	if ref.Version <= 0 {
		out.Label = ref.Label
		if out.Label == "" {
			out.Label = DefaultPromptLabel
		}
	}
	out.Messages = slices.Clone(rp.Messages)
	out.Variables = slices.Clone(rp.Variables)
	for i, v := range out.Variables {
		if v.Required != nil {
			required := *v.Required
			out.Variables[i].Required = &required
		}
	}
	out.Includes = slices.Clone(rp.Includes)
	return &out
}

// SecretInfo is what bobr shows of a secret: its name and when it was last set, never its value.
type SecretInfo struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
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
	ActorKind       string   // "key" | "user" | "system"
	ActorRole       Role4Key // the caller's role; "" for a write bobr makes itself
	ActorGrants     []string // prompts: the caller's grants on a write a prompts grant may open; nil otherwise
	OnBehalfOf      string
	ExpectedVersion *int64 // nil means do not check
	RevertOf        *int64
	OriginAt        *time.Time // when the version was first made, elsewhere; nil for none (admin only)
	OriginBy        string     // who first made it; needs OriginAt
	DryRun          bool       // validate and compute the change, write nothing; the returned Change has ID 0
	// RenameFrom is the object's name before this write: the write moves that object to Name, with its history.
	// ExpectedVersion then names the version of that object. "" for any other write.
	RenameFrom string
}

// Audit is who makes a key or secret write, and why. The store writes it on the change row.
type Audit struct {
	Reason     string // X-Bobr-Reason: the change's note; "" when none
	Actor      string // key name, user email, or the part of bobr that writes, like "gateway"
	ActorKind  string // "key" | "user" | "system"
	OnBehalfOf string // X-Bobr-On-Behalf-Of, optional
}

var (
	ErrNotFound        = errors.New("not found")
	ErrVersionConflict = errors.New("version conflict")
	ErrNoChange        = errors.New("no change")      // the new spec equals the stored one
	ErrExists          = errors.New("already exists") // a project or key name that is taken
	ErrInvalid         = errors.New("invalid")        // a write the store refuses, or a call bobr refuses; wrap it with the reason: Errorf(ErrInvalid, "...")
	ErrConflict        = errors.New("conflict")       // a write the stored state forbids, such as revoking the project's last admin key; wrap it with the reason
	ErrUnreadable      = errors.New("unreadable")     // a call that needs a stored object this binary cannot decode; wrap it with which
	ErrForbidden       = errors.New("forbidden")      // the caller's role may not make this write; 403
	ErrCheckFailed     = errors.New("check failed")   // a promotion check failed; 409; wrapped by *CheckError
	ErrBusy            = errors.New("busy")           // a write that would wait for a lock another write holds: try it again later
)

// ErrNoModel is a resolve of an operation that sets no model when the request names none: its callers name the
// model of each call. It wraps ErrInvalid, so errors.Is finds it as either, and a call still answers 400 invalid.
var ErrNoModel = fmt.Errorf("no model: %w", ErrInvalid)

// CheckResult is one promotion check's answer.
type CheckResult struct {
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	Message  string `json:"message,omitempty"`
	Advisory bool   `json:"advisory,omitempty"` // a failed advisory result is shown and never refuses a move
}

// CheckError is a refusal by one or more failed checks. It wraps ErrCheckFailed.
type CheckError struct{ Checks []CheckResult }

// Error is "checks failed: <name>: <message>; <name>: <message>", the failed checks only.
func (e *CheckError) Error() string {
	var failed []string
	for _, c := range e.Checks {
		if !c.OK {
			failed = append(failed, c.Name+": "+c.Message)
		}
	}
	return "checks failed: " + strings.Join(failed, "; ")
}

// Unwrap returns ErrCheckFailed.
func (e *CheckError) Unwrap() error { return ErrCheckFailed }

// Store is bobr's database.
type Store interface {
	// CreateProject creates a project and its first admin key in one
	// transaction, with the key's change row (reason "project created", actor
	// and actor kind "bootstrap"), and returns that change. admin.Role must be
	// RoleAdmin and admin.Project must equal name, else ErrInvalid; an invalid
	// name is ErrInvalid too. With onlyIfFirst, ErrExists means a project
	// already exists: the check and the inserts run under a lock held to the
	// end of the transaction, so two servers that bootstrap at once cannot
	// both create a first project. Without it, ErrExists means the name is
	// taken.
	CreateProject(ctx context.Context, name string, admin APIKey, sha256Hex string, onlyIfFirst bool) (*Change, error)
	ListProjects(ctx context.Context) ([]string, error)

	GetObject(ctx context.Context, project string, kind Kind, name string) (*Object, error)
	ListObjects(ctx context.Context, project string, kind Kind) ([]Object, error)
	// Put writes the object and its change row in one transaction.
	Put(ctx context.Context, in PutObject) (*Object, *Change, error)
	// PutMany writes every put in one transaction: all of them or none. A put
	// whose spec equals the stored one is skipped, not an error. It returns the
	// objects and changes written, in input order. DryRun must be the same on
	// every put; with it, nothing is written and the results are what would be
	// written, with change IDs 0. A batch that mixes DryRun values is
	// ErrInvalid. An error names the object it is about and wraps the error
	// Put would return for it, such as ErrVersionConflict.
	PutMany(ctx context.Context, puts []PutObject) ([]Object, []Change, error)
	GetChange(ctx context.Context, project string, id int64) (*Change, error)
	// GetChangeSet returns a change set and its changes in id order. ErrNotFound when the project has no such set.
	GetChangeSet(ctx context.Context, project string, id int64) (*ChangeSet, []Change, error)
	// ListChangesBy returns the changes f picks, newest first. With f.CollapseSets, a change set appears once, as
	// its newest change f keeps, and a later page does not bring it back.
	ListChangesBy(ctx context.Context, project string, f ChangeFilter) ([]Change, error)
	// ListChangeSets returns the change sets f picks, newest first.
	ListChangeSets(ctx context.Context, project string, f ChangeSetFilter) ([]ChangeSet, error)
	// GetChangeSets returns the sets of ids that exist in project, in id order; unknown ids are left out.
	GetChangeSets(ctx context.Context, project string, ids []int64) ([]ChangeSet, error)
	// SetChangeOrigin sets the original time and author of a change that has none and answers the change. It
	// writes one change of kind origin with a's actor and reason in the same transaction. A change that has one
	// is ErrConflict; no such change is ErrNotFound; a change of a kind in ChangeOnlyKinds is ErrInvalid.
	SetChangeOrigin(ctx context.Context, project string, id int64, at time.Time, by string, a Audit) (*Change, error)
	// ListChanges returns changes newest first. kind "" means every kind and
	// name "" every name. beforeID 0 starts at the newest change; otherwise
	// only changes with an ID below it are returned. limit 0 means 50, max 500.
	ListChanges(ctx context.Context, project string, kind Kind, name string, beforeID int64, limit int) ([]Change, error)
	LastChangeID(ctx context.Context, project string) (int64, error)
	LoadSnapshot(ctx context.Context, project string) (*Snapshot, error)

	// WebhookDue returns the projects with a change after their change webhook cursor whose next try is
	// due. A project with no cursor counts as at change 0.
	WebhookDue(ctx context.Context) ([]string, error)
	// DeliverWebhook claims the project's change webhook cursor, making it at 0 when it has none, and calls
	// deliver with up to limit changes after it, oldest first, and the tries that failed in a row. Only one
	// process holds a cursor at a time: claimed is false when another does, or when its next try is not due.
	// The cursor moves past the first done changes. retryIn above 0 adds 1 to tries and puts the next try
	// retryIn from now; 0 sets tries to 0. With no change after the cursor, deliver is not called.
	DeliverWebhook(ctx context.Context, project string, limit int,
		deliver func(changes []Change, tries int) (done int, retryIn time.Duration)) (claimed bool, err error)

	// CreateKey, RevokeKey, PutSecret and DeleteSecret write their change row in the same
	// transaction, with kind key or secret, and return it. Its Before and
	// After never hold a key or a secret value.

	// CreateKey stores a new key. A taken name is ErrExists.
	CreateKey(ctx context.Context, key APIKey, sha256Hex string, a Audit) (*Change, error)
	FindKey(ctx context.Context, sha256Hex string) (*APIKey, error)
	// FindKeys returns the keys with these hashes by hash, revoked or not, in one query; a hash no key has is not
	// in the map. The API's key check calls it with every key its waiting requests send.
	FindKeys(ctx context.Context, sha256Hexes []string) (map[string]APIKey, error)
	ListKeys(ctx context.Context, project string) ([]APIKey, error)
	// TouchKeys sets each key's last_used_at to the later of the stored time and the given one, by key id, in one
	// statement. An id no key has is skipped.
	TouchKeys(ctx context.Context, used map[string]time.Time) error
	// RevokeKey sets the key's RevokedAt and returns the revoked key. A key
	// already revoked is returned as it is, with a nil Change; nothing is written.
	// Revoking the project's last live admin key is an error wrapping ErrConflict
	// ("this is the project's last admin key"), decided inside the write's
	// transaction, so two revokes at once cannot both pass.
	RevokeKey(ctx context.Context, project, id string, a Audit) (*APIKey, *Change, error)
	// RenameKey renames a key, relabels its history, records its former name and rewrites the budgets and the quota
	// that name it as a caller, in one transaction; two or more changes share a change set. The key's secret, role
	// and grants stay. A revoked key and a name out of KeyNameRule are ErrInvalid; a name another key has, revoked keys
	// included, or a former name of another key is ErrConflict. A dry run writes nothing and answers ids 0.
	RenameKey(ctx context.Context, project, id, to string, a Audit, dryRun bool) (*ChangeSet, *APIKey, []Change, error)
	// RevokeKeys revokes every live key of ids in one transaction, one change row each; two or more changes share a
	// change set. A key already revoked is answered as it is. An unknown id is ErrNotFound, a batch that leaves no live
	// admin key ErrConflict; either writes nothing. A dry run answers ids 0 and writes nothing. The keys come back in
	// the order of ids, as they are after the write.
	RevokeKeys(ctx context.Context, project string, ids []string, a Audit, dryRun bool) (*ChangeSet, []APIKey, []Change, error)
	// UpdateKeyRoles sets role on every key of ids, with the same rules; a revoked key is ErrInvalid, and so is a key
	// with a tenant or grants given a role other than call or change.
	UpdateKeyRoles(ctx context.Context, project string, ids []string, role Role4Key, a Audit, dryRun bool) (*ChangeSet, []APIKey, []Change, error)

	// PutSecret creates or replaces a secret.
	PutSecret(ctx context.Context, project, name string, ciphertext []byte, a Audit) (*Change, error)
	GetSecret(ctx context.Context, project, name string) ([]byte, error)
	// ListSecrets returns the project's secrets by name, never their values.
	ListSecrets(ctx context.Context, project string) ([]SecretInfo, error)
	// DeleteSecret deletes a secret and writes its change row. A secret that
	// does not exist is ErrNotFound. One that has a user (SecretUsers) is
	// ErrConflict, naming those users.
	DeleteSecret(ctx context.Context, project, name string, a Audit) (*Change, error)
	// SecretUsers names what DeleteSecret refuses for: each user a rule of
	// the store's secretUseRules names, in rule order, as
	// "<kind> <name> (<field>)", such as "vendor openai (key_ref)". An object
	// this binary cannot decode still counts.
	SecretUsers(ctx context.Context, project, name string) ([]string, error)

	// InsertCalls stores ledger rows and returns how many it stored. A row
	// whose (project, external_id) already exists is skipped, not an error; an
	// empty ExternalID is stored as NULL.
	InsertCalls(ctx context.Context, rows []CallRow) (inserted int64, err error)
	GetCall(ctx context.Context, project, id string) (*CallRow, error)
	ListCalls(ctx context.Context, project string, f CallFilter) (rows []CallRow, nextCursor string, err error)
	// Spend sums ledger rows for GET /admin/v1/spend, ordered by Day, then by
	// Key, and then one more row with Total true: the sums over every row the
	// filter keeps, each call counted once. An unknown By or Interval, Interval
	// "day" with By "day", or a Limit outside 0 to 1000, is ErrInvalid.
	Spend(ctx context.Context, project string, f SpendFilter) ([]SpendRow, error)

	// PutCapture stores c's CallID, Project, Operation, CreatedAt and ExpiresAt with
	// the two sealed texts. It ignores c.Request and c.Response, the plaintext,
	// and never writes them. It stores nothing, with no error, when the store
	// holds c.Operation as sensitive now, or when c.TraceID is capture off. It
	// waits for a write in progress that holds c.Project's or c.TraceID's lock,
	// a moment at most: when the write holds it longer, it answers ErrBusy and
	// stores nothing, and the capture is tried again later.
	PutCapture(ctx context.Context, c Capture, ciphertextRequest, ciphertextResponse []byte) error
	GetCapture(ctx context.Context, project, callID string) (ciphertextRequest, ciphertextResponse []byte, err error)
	DeleteExpiredCaptures(ctx context.Context, now time.Time) (int64, error)

	// TryLock takes the lock named name if no process on this database holds it, and returns
	// the func that gives it back. ok is false when another process, or this one, holds it.
	// A lock lives as long as the connection it was taken on: when that breaks, the lock is
	// gone, so whatever holds one must be safe if another process takes it at the same time.
	TryLock(ctx context.Context, name string) (unlock func(), ok bool, err error)

	// A workstream's store methods are an interface in its own file in internal/core (core.CacheStore,
	// core.BudgetStore and so on), embedded here by one line under its slot below. *store.PG implements
	// it in internal/store/<workstream>_*.go, with stubs that answer store.ErrNotBuilt until the task
	// that builds each method fills it. Keep the blank line before each slot, so two workstreams that
	// each add their line merge cleanly.

	// cache: the response cache's store interface.
	CacheStore

	// budgets: the budgets' store interface.
	BudgetStore

	// batch: the batch lane's store interface.
	BatchStore

	// prompts: the prompt store's store interface.
	PromptStore

	// evals: the eval runner's store interface.
	EvalStore

	// ab: the experiments' store interface.
	ABStore

	// catalog: the model catalog's store interface.
	CatalogStore

	// inbox: the inbox's store interface.
	InboxStore
	VendorKeyStore

	// adapters: the vendor adapters' store interface.
	VerdictStore

	// observability: the spans' and the analytics feed's store interface.
	ObservabilityStore
	TraceStore
	TraceExtraStore

	// tenancy: the tenants' store interface.
	TenantKeyStore
	PickStore
	TenantDataStore

	// surfaces: the CLI's, MCP's and web app's store interface.
}

// ResolveInput is what a call says about itself before resolution.
type ResolveInput struct {
	Project   string
	Operation string // "" means the caller named none
	// RequestedModel is the model in the request body. It runs when no level sets a model, and over the
	// project defaults' and the group's model for a new operation or one in group unsorted.
	RequestedModel string
	Type           OperationType
	Tenant         string
	Caller         string // the key or person making the call: the ledger row's caller
	Entity         string
	UnitKey        string
	Lane           string // "" or LaneSync for a live call; only the batch workstream resolves another lane
	// Variant is the variant the caller named; "" draws one. It may name a variant of weight 0.
	Variant string
	// Fallback asks for the stable variant instead of a draw: what an SDK runs while the gateway is down.
	Fallback bool
	// Override is merged last, after the scope overrides: an eval run's or a climb's settings. nil for none.
	Override *Settings

	// tenancy: the call's own pick and privacy requirement.
	Pick    string       // the per-call pick (X-Bobr-Pick); "" for none
	Privacy *PrivacyNeed // the call's own requirement (X-Bobr-Privacy); nil for none
}

// Resolved is the one config a call runs with.
// GET /admin/v1/resolve returns it as JSON.
type Resolved struct {
	Operation    string          `json:"operation"`
	Group        string          `json:"group"`
	Variant      string          `json:"variant"`
	Type         OperationType   `json:"type"`
	Sensitive    bool            `json:"sensitive"`
	Settings     Settings        `json:"settings"`
	ModelName    string          `json:"model_name"`
	ModelVersion int64           `json:"model_version"`
	Prompt       *ResolvedPrompt `json:"prompt,omitempty"` // the bound prompt, expanded; set by the prompt resolver
	// PromptLatest is the snapshot's newest version of every prompt, set by the prompt resolver on every chat
	// call, so the fill step can check an X-Bobr-Prompt header without the snapshot. Not in JSON, so not in
	// ConfigHash.
	PromptLatest map[string]int64 `json:"-"`
	// PromptFromOverride is set by the prompt resolver when ResolveInput.Override (an eval run's or a climb's
	// settings) binds the prompt, so the fill step's refusal names the call's settings, not the operation. Not in
	// JSON, so not in ConfigHash.
	PromptFromOverride bool `json:"-"`
	// Model is the model's spec, with Model.Route set to the effective route
	// of this call: EffectiveRoute(ModelName, the model's route,
	// Settings.Vendors). The resolver builds it and the router walks
	// Model.Route as it is given, and never reads the route from the snapshot.
	Model      ModelSpec `json:"model"`
	ConfigHash string    `json:"config_hash"`
	// Lane is the lane this config runs on: "" for every sync resolve, "flex" or "batch" when the batch
	// workstream's lane resolver resolved that lane. When it is set, Model.Route is that lane's route.
	Lane string `json:"lane,omitempty"`
	// Vendors holds every vendor the effective route names, so an SDK can call
	// the first one directly when the gateway is down.
	Vendors map[string]VendorEndpoint `json:"vendors,omitempty"`
	// Experiment is the A/B experiment the variant was drawn for; "" for none. Not in ConfigHash.
	Experiment string `json:"experiment,omitempty"`
	// NoDirectFallback tells an SDK never to call a vendor directly for this config, even while the
	// gateway is down: a hard budget or a privacy rule would not hold there. Not in ConfigHash.
	NoDirectFallback bool `json:"no_direct_fallback,omitempty"`
	// BudgetSwitch is set when a spent budget moved the call to a cheaper model; not in ConfigHash.
	BudgetSwitch *BudgetSwitch `json:"budget_switch,omitempty"`

	// tenancy: set by the tenancy resolver wrapper; in ConfigHash, and empty for a call that uses none of it.
	Privacy *PrivacyNeed `json:"privacy,omitempty"` // the call's requirement; nil when it has none
	Picked  string       `json:"picked,omitempty"`  // the model picked; "" for none
	Dropped []RouteDrop  `json:"dropped,omitempty"` // the route entries left out, and why
}

// VendorEndpoint is where a vendor's API is and how to call it. It never holds
// the key reference or the headers.
type VendorEndpoint struct {
	Adapter        string `json:"adapter"` // "openai" | "anthropic"
	BaseURL        string `json:"base_url"`
	KeyHeader      string `json:"key_header,omitempty"`       // "" means the adapter's default: "Authorization: Bearer <key>" for openai, "x-api-key: <key>" for anthropic; set sends "<KeyHeader>: <key>"
	MaxTokensField string `json:"max_tokens_field,omitempty"` // "" means "max_tokens"; the only other value is "max_completion_tokens"
}

// CaptureOn reports whether the call's texts may be captured: the operation is
// not sensitive, and the capture setting is unset or true.
func (r *Resolved) CaptureOn() bool {
	return !r.Sensitive && (r.Settings.Capture == nil || *r.Settings.Capture)
}

// Resolver turns a call's input and a snapshot into the config the call runs with.
type Resolver interface {
	Resolve(ctx context.Context, snap *Snapshot, in ResolveInput) (*Resolved, error)
}

// Target is one vendor a request can be sent to.
type Target struct {
	Project        string // circuit breakers and limits are kept per project
	Model          string // bobr's model name
	Vendor         string
	Adapter        string
	BaseURL        string
	APIKey         string
	KeyHeader      string // from VendorSpec: "" means the adapter's default: "Authorization: Bearer <key>" for openai, "x-api-key: <key>" for anthropic; set sends "<KeyHeader>: <key>"
	Headers        map[string]string
	MaxTokensField string // from VendorSpec: "" means "max_tokens"
	VendorModel    string
	ServiceTier    string
	Route          RouteVendor
	Tier           int // 0-based index of the tier in the effective route

	// adapters: what the adapters need beyond the foundation's fields. simple.TargetFor fills them.
	VendorSpec      VendorSpec            // the vendor's whole spec: auth mode, platform, region, query, mapping
	Dialect         Dialect               // MergeDialect(the vendor's, the route vendor's)
	Via             OperationType         // Route.Via
	ThinkingBudgets map[ThinkingLevel]int // the route vendor's capabilities when set, else the model's
	NoTemperature   bool                  // RouteVendor.DropsTemperature of the entry: no codec writes a temperature

	// tenancy: ExtraBody holds top-level body fields the adapter adds, never over a field it wrote: a privacy claim's
	// (Route.Send), merged into the route entry's own (Route.Body) when it sets any. An adapter sends a field it wrote
	// only when it holds the value here, and else fails with kind privacy, sending nothing.
	ExtraBody map[string]json.RawMessage
}

// VendorError is the only error type an adapter returns for a vendor failure.
type VendorError struct {
	Kind       ErrorKind
	HTTPStatus int
	RetryAfter time.Duration
	Message    string // the vendor's message, never the request text

	// Account is set on a gate's circuit_open refusal by the vendor's account circuit, which only an auth or
	// billing answer opens. A route circuit's refusal (server errors, timeouts) and every other error leave it false.
	Account bool

	// NotSent is set on an adapter's refusal of a call it cannot serve as asked (voice_settings, multichannel, a
	// response_format, an image edit), made before anything went to the vendor. The caller's request chose the
	// refusal, not the vendor's health, so it never counts toward a gate's circuit, and its attempt's ledger row
	// has status refused: no vendor failure, so no gone streak and no call sent. The route engine sets it too on
	// an attempt the route's reserve_ms skipped (Reserve), which never reached the vendor either.
	NotSent bool

	// Declined names the field of the caller's request that a vendor answered it does not take, such as an image
	// call's aspect_ratio on a host that takes none. The adapter makes such an answer unavailable, so the route tries
	// its next vendor. The vendor saw the call, so its row is an error, but the caller's request chose the failure,
	// not the vendor's health: like NotSent, it never counts toward a gate's circuit, and its row carries the fact
	// declined=<field>, which no gone streak counts.
	Declined string

	// Reserve is set by the route engine on an attempt it cut short, or skipped, to keep the route's reserve_ms
	// for its last tier. The caller's deadline ended it, not the vendor, so like NotSent it never counts toward a
	// gate's circuit. A skipped attempt also carries NotSent; a cut one was sent, and its row is an error.
	Reserve bool

	// FirstToken is set on a streamed attempt that its route vendor's first_token_ms cut before the vendor sent any
	// output: no content and no reasoning. A gate counts that timeout toward the circuit once the try ran for
	// first_token_ms, as it counts any timeout that ran for the entry's timeout_ms, so a vendor that takes requests
	// and never streams opens the circuit.
	FirstToken bool

	// FirstAnswer is set on a streamed attempt that its route vendor's first_answer_ms cut before its first text or
	// tool call delta, reasoning or not. It is the route's choice, not the vendor's load: a model that reasons
	// without streaming its reasoning sends nothing until its answer. So a gate counts it only as a plain timeout,
	// once the try ran for 5 s or its timeout_ms, never at first_answer_ms; a pool's concurrency learner never reads
	// it as load; and a sensitive row keeps its message, bobr's fixed text, as for Reserve.
	FirstAnswer bool

	// Thinking is set, with FirstAnswer, on a streamed attempt that its route vendor's first_answer_ms cut after the
	// vendor streamed reasoning. The vendor is working, only slower to start its answer than the route allows, so
	// like Reserve the cut never counts toward a gate's circuit.
	Thinking bool

	// Waited is set by the route engine on a call's error, never an attempt's, when a route vendor's retry_ms ran out
	// in the call, stopping a retry, whatever ended the call: bobr already waited as long as the route allows, so the
	// answer tells the caller not to retry it (x-should-retry false), even for a kind bobr refused before sending,
	// which says true.
	Waited bool

	// EntryRate is set, with kind limited and NotSent, on a try refused before it was admitted or sent because the
	// bucket of the rate limit at entry its route entry names (RouteVendor.RateLimit) held no request for the call. It
	// says the call's bucket was full, often one tenant's, not that the entry is busy: the call leaves the entry out
	// as step 3a would and writes no row for the try, every reader of the entry's rules moves on to the next entry
	// whatever its rule for limited (route.MovesOn), the engine never answers it over another failed try, a session
	// pin on the entry stays, and a gate gives back the rpm token the try took.
	EntryRate bool

	// Committed is set by an adapter on a call the caller did not stream that it read from the vendor's stream
	// (dialect upstream stream), when the stream failed after the vendor's first output: text, reasoning or a tool
	// call. The vendor already made and billed that output, so the call is not sent again: the attempt is committed
	// (Attempt.Committed), as a streamed attempt is once its first chunk went to the caller.
	Committed bool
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
//
// A method returns a response, or an error that is a *VendorError for every
// vendor failure. It may return both: when the vendor answered 200 and billed
// the call but the adapter turns the answer into an error (ErrEmptyOutput,
// ErrRefused), the response comes back with the error and carries the usage,
// so the attempt's row records what the vendor charged.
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
	Usage      Usage        // what the vendor billed; may be set with Err, when the vendor answered and bobr refused the answer
	HTTPStatus int
	// ThinkingSent is the level sent to this target: ThinkingMapper.Map of the
	// target's capabilities (Target.Route.Capabilities when set, else the
	// model's) and the level asked, stepped down until its thinking budget fits under MaxTokens
	// (Capabilities.ThinkingWithin). Empty when nothing was sent.
	ThinkingSent ThinkingLevel
	// MaxTokens is the max tokens sent to this target, after its route entry's cap; 0 when none was sent or the
	// call sent no chat request.
	MaxTokens int
	Committed bool        // a stream already sent its first chunk, or Err is Committed; the router stops after this attempt whatever Err says
	Budget    *BudgetMark // how a budget acted on this attempt; nil for none. Set by an admitter or a router wrapper.
}

// Send performs one attempt. The route engine calls it once per target it tries.
// For a streamed call it returns only when the stream has ended, so the Attempt
// holds the final usage and a failure in the middle of the stream; it sets
// Committed once the first chunk has gone to the client. Everything a send can
// report is in the Attempt: a failure is Attempt.Err.
type Send func(ctx context.Context, t Target) Attempt

// RouteHints is what the caller tells the route engine beyond the resolved config.
type RouteHints struct {
	SessionID string // X-Bobr-Session or Request.SessionID; "" means none
	// CacheKey says which calls share a prompt-cache prefix, so the router can
	// keep them on one vendor: Request.PromptCacheKey, else the hex SHA-256 of
	// the tools, system and messages up to and including the last part with a
	// cache hint; "" when nothing is marked. The pipeline computes it after the cache plan.
	CacheKey string
	// The call, for router wrappers (budgets, pools, session pinning).
	CallID, Tenant, Caller, Entity, UnitKey string
	InputTokens                             int // the bytes of the request's text parts / 4; 0 for a call that is not a chat
	MaxTokens                               int // the max tokens sent; 0 when unset
	// Reserve is the part of the call's deadline the route keeps for its last tier: X-Bobr-Reserve-Ms, else the
	// model's reserve_ms. 0 for none, and always 0 for a call with no deadline of its own.
	Reserve time.Duration
}

// Router runs a call across the tiers of its model's route.
type Router interface {
	// Do tries targets in the order of r.Model.Route, the effective route the
	// resolver built, until one succeeds or the rules say stop. It never reads
	// the route from snap.
	// Do calls Gate.Allow before each target. A refused target is reported to
	// onAttempt as an Attempt with that Target and Err set to the refusal, with
	// no send and no done. An allowed target gets send, then
	// done(att.Usage, att.Err), then onAttempt(att); with a ScoringGate, the
	// send's context carries the try's score (ScoreAttempt). Do stops after an attempt
	// with Committed set or with no error. It returns nil on success; when every
	// target failed or was refused, the last error from a vendor the call was
	// actually sent to as a *VendorError, or the last refusal when nothing was
	// sent; or an error wrapping ErrInvalid when the model has no route.
	Do(ctx context.Context, snap *Snapshot, r *Resolved, h RouteHints, send Send, onAttempt func(Attempt)) error
}

// Gate decides whether a target may be tried now: circuit breaker and limits.
type Gate interface {
	// Allow reports whether the target may be tried now. refused is nil when it
	// may: the caller must then call done exactly once, when the attempt has
	// ended (for a stream, when the stream has ended), with its usage and its
	// error (nil on success). The usage counts toward the TPM limit. When the
	// target must be skipped, done is nil, refused.Kind is ErrCircuitOpen or
	// ErrLimited, and refused.RetryAfter is the time until the target may be
	// tried again. refused.Account is true when the vendor's account circuit,
	// which an auth or billing answer opened, refused it.
	Allow(t Target) (done func(u Usage, err *VendorError), refused *VendorError)
}

// ScoringGate is a Gate that can score a try before it ends. A router whose gate has it asks with AllowScored and
// sends the try with score on its context (WithScore), so a send that knows its outcome early settles the
// circuits then (ScoreAttempt): a realtime socket at its 101, not when it closes hours later.
type ScoringGate interface {
	Gate
	// AllowScored is Allow, plus score. score settles the try's circuits with err (nil is a success) at once;
	// done then still gives back the concurrency slot and charges the usage, but its error counts toward no
	// circuit. Only the first of score and done settles the circuits: a score after done does nothing.
	AllowScored(t Target) (score func(err *VendorError), done func(u Usage, err *VendorError), refused *VendorError)
}

type scoreKey struct{}

// WithScore is ctx with the score of the try it is sent with, for ScoreAttempt.
func WithScore(ctx context.Context, score func(err *VendorError)) context.Context {
	return context.WithValue(ctx, scoreKey{}, score)
}

// ScoreAttempt settles the circuits of the try ctx was sent with, with err (nil is a success), before the try
// ends: how it ends later counts toward no circuit. It does nothing when the router's gate cannot score early.
func ScoreAttempt(ctx context.Context, err *VendorError) {
	if score, ok := ctx.Value(scoreKey{}).(func(*VendorError)); ok && score != nil {
		score(err)
	}
}

// ThinkingMapper maps the thinking level a call asks for onto the levels a model accepts.
type ThinkingMapper interface {
	// Map returns the level to send for the level asked. It never returns ThinkingNone unless asked is ThinkingNone and caps allow it.
	Map(caps Capabilities, asked ThinkingLevel) (sent ThinkingLevel)
}

// Pricer computes the cost of one attempt. The pipeline calls it for every
// attempt whose usage is not zero, failed ones included, and records
// CostNone itself for an attempt with no usage. A row's cost source is CostNone
// when the attempt has no usage or no price.
type Pricer interface {
	Cost(model ModelSpec, rv RouteVendor, u Usage) (usd float64, source CostSource)
}

// Ledger records rows without blocking the call.
type Ledger interface {
	Record(row CallRow)
	Close(ctx context.Context) error // flushes
}

// Capturer stores the request and response text of calls.
//
// The pipeline calls Capture only when r.CaptureOn(), before it records the
// attempt row, and sets row.HasCapture to what Capture returned. The store
// reads has_capture as true only while the capture is stored, so a row never
// says has_capture: true for text that was not kept. Capture re-checks
// row.Sensitive and stores nothing when it is set.
type Capturer interface {
	// Capture stores the texts under row.CallID. It returns true when the
	// capture was stored or accepted for storing.
	Capture(ctx context.Context, row CallRow, request, response []byte) bool
}

// SecretBox encrypts secrets and captures at rest. A box seals for one purpose
// with its own key, and aad (associated data) binds a sealed text to what it
// belongs to: Open succeeds only with the aad Seal was given.
type SecretBox interface {
	Seal(plaintext, aad []byte) ([]byte, error)
	Open(sealed, aad []byte) ([]byte, error)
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

	// tenancy: the tenant a key is bound to ("" for none), and the grants it carries.
	Tenant string   `json:"tenant,omitempty"`
	Grants []string `json:"grants,omitempty"`
}
