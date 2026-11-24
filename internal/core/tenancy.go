// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// tenancy: privacy routing, allowed model picks and tenant vendor keys. The types, constants, helpers and store
// interfaces every task of the tenancy workstream shares.

// PrivacyNeed is what a call requires of the vendor that serves it.
type PrivacyNeed struct {
	ZDR        bool     `json:"zdr,omitempty"`
	NoTraining bool     `json:"no_training,omitempty"`
	Regions    []string `json:"regions,omitempty"` // allowed regions; empty means any
}

// PrivacyLevel is how a vendor offers a property: not at all, for every call on the account, or on request.
type PrivacyLevel string

const (
	PrivacyNone    PrivacyLevel = ""
	PrivacyAccount PrivacyLevel = "account"
	PrivacyRequest PrivacyLevel = "request"
)

// VendorPrivacy is what a vendor, a route entry or a tenant key declares about where data goes.
type VendorPrivacy struct {
	ZDR        PrivacyLevel `json:"zdr,omitempty"`
	NoTraining PrivacyLevel `json:"no_training,omitempty"`
	Regions    []string     `json:"regions,omitempty"`  // where the vendor processes data; none means unknown
	Evidence   string       `json:"evidence,omitempty"` // why the account claims hold: a contract, a settings page
	Request    *SendExtra   `json:"request,omitempty"`  // added to a call that relies on a "request" claim
}

// SendExtra is what bobr adds to one vendor request: headers, and top-level body fields.
type SendExtra struct {
	Headers map[string]string          `json:"headers,omitempty"`
	Body    map[string]json.RawMessage `json:"body,omitempty"`
}

// PickPolicy lists the models a caller may pick. Settings.Picks nil inherits; a policy with no models turns picks off.
type PickPolicy struct {
	Models []PickModel `json:"models"` // empty: no picks at this level
}

// PickModel is one model a caller may pick.
type PickModel struct {
	Model  string `json:"model"`
	OwnKey bool   `json:"own_key,omitempty"` // only when the call runs on the tenant's own key
}

// TenantKeyMode is a tenant key's own mode: what a call does when the key fails. "" means KeyModeFallback.
type TenantKeyMode string

const (
	KeyModeFallback  TenantKeyMode = "fallback"  // move on to the operator's route
	KeyModeExclusive TenantKeyMode = "exclusive" // the tenant's key or an error
)

// TenantKeyUse is the tenant_keys setting: whether an operation uses tenant keys. "" means TenantKeysUse.
type TenantKeyUse string

const (
	TenantKeysUse      TenantKeyUse = "use"      // tenant keys first, then the operator's route as each key's mode allows
	TenantKeysRequired TenantKeyUse = "required" // tenant keys only; none is tenant_key_required
	TenantKeysOff      TenantKeyUse = "off"      // the route as is
)

// TenantKey is one tenant's key for one vendor. Sealed is never marshaled.
type TenantKey struct {
	ID        string         `json:"id"` // "tk_" + 26 characters
	Project   string         `json:"project"`
	Tenant    string         `json:"tenant"`
	Vendor    string         `json:"vendor"`
	Hint      string         `json:"hint"` // the last 4 characters
	Privacy   *VendorPrivacy `json:"privacy,omitempty"`
	Verified  string         `json:"verified"` // "ok" | "unverified"
	Mode      TenantKeyMode  `json:"mode"`     // "fallback" | "exclusive"
	CreatedAt time.Time      `json:"created_at"`
	CreatedBy string         `json:"created_by"`
	RevokedAt *time.Time     `json:"revoked_at,omitempty"`
	Sealed    []byte         `json:"-"`
}

// KeyHealth is what the ledger says about one tenant key.
type KeyHealth struct {
	LastOKAt      *time.Time `json:"last_ok_at,omitempty"`
	LastErrorAt   *time.Time `json:"last_error_at,omitempty"`
	LastErrorKind ErrorKind  `json:"last_error_kind,omitempty"`
	Calls30d      int64      `json:"calls_30d"`
}

// Pick is a stored pick: a model for a tenant, an entity or both, on an operation or a group (exactly one).
type Pick struct {
	Project   string    `json:"project"`
	Operation string    `json:"operation,omitempty"`
	Group     string    `json:"group,omitempty"`
	Tenant    string    `json:"tenant,omitempty"`
	Entity    string    `json:"entity,omitempty"`
	Model     string    `json:"model"`
	SetAt     time.Time `json:"set_at"`
	SetBy     string    `json:"set_by"`
}

// PickFilter narrows ListPicks; "" does not filter. Limit 0 means the store's default.
type PickFilter struct {
	Operation, Group, Tenant, Entity string
	Limit                            int
	Cursor                           string
}

// RouteDrop is a route entry a resolver wrapper left out, and why.
type RouteDrop struct {
	Vendor     string `json:"vendor"`
	Credential string `json:"credential,omitempty"` // the tenant key id, "" for the operator's key
	Reason     string `json:"reason"`
}

// Refusal is a call bobr refuses before sending. The pipeline answers Status with Code and
// writes one row with status "refused" and error kind Kind.
type Refusal struct {
	Status  int
	Code    string
	Kind    ErrorKind
	Message string
}

func (r *Refusal) Error() string { return r.Message }

const (
	CodePickNotAllowed    = "pick_not_allowed"
	CodeTenantKeyRequired = "tenant_key_required"
	CodeTenantKeyRejected = "tenant_key_rejected"
)

// Change kinds of the picks and tenant_keys tables: audited, not revertible, not registry objects.
const (
	KindPick      Kind = "pick"
	KindTenantKey Kind = "tenant_key"
)

// GrantTenantKeys lets a key below admin set and revoke tenant keys.
const GrantTenantKeys = "tenant_keys"

// HasGrant reports whether p's key carries grant.
func HasGrant(p Principal, grant string) bool {
	return slices.Contains(p.Grants, grant)
}

const (
	HeaderPick    = "X-Bobr-Pick"
	HeaderPrivacy = "X-Bobr-Privacy"
	HeaderPayer   = "X-Bobr-Payer"
)

const (
	MaxTenantKeys     = 10000 // live tenant keys per project
	MaxPicks          = 10000 // stored picks per project
	MaxPickModels     = 50    // models per allow-list
	MaxPrivacyItems   = 16    // items in one X-Bobr-Privacy
	MaxPrivacyRegions = 16    // regions per vendor, route entry, key or requirement
	MaxTenantKeyBytes = 4096  // printable ASCII
)

// PickKey is the snapshot key of a stored pick: the four values joined with "\x00".
func PickKey(operation, group, tenant, entity string) string {
	return strings.Join([]string{operation, group, tenant, entity}, "\x00")
}

// PickRank orders stored picks from the widest to the narrowest: who*2 + target, where who is 1 for a
// tenant, 2 for an entity and 3 for both, and target is 0 for a group and 1 for an operation.
func PickRank(p Pick) int {
	who := 0
	if p.Tenant != "" {
		who++
	}
	if p.Entity != "" {
		who += 2
	}
	target := 0
	if p.Operation != "" {
		target = 1
	}
	return who*2 + target
}

// AllowedPick answers the entry for model when policy allows it. own (the model the call resolved to before
// any pick) is always allowed, as PickModel{Model: own}. A nil policy or one with no models allows only own.
func AllowedPick(policy *PickPolicy, own, model string) (PickModel, bool) {
	if model == own {
		return PickModel{Model: own}, true
	}
	if policy == nil {
		return PickModel{}, false
	}
	for _, m := range policy.Models {
		if m.Model == model {
			return m, true
		}
	}
	return PickModel{}, false
}

// TenantKeyStore keeps tenant keys. Embedded in Store.
type TenantKeyStore interface {
	// PutTenantKey stores k as the live key of (k.Project, k.Tenant, k.Vendor), revoking and
	// shredding the live key it replaces, and writes one change row of kind tenant_key.
	// k.Mode "" takes the mode of the key it replaces, else KeyModeFallback.
	PutTenantKey(ctx context.Context, k TenantKey, a Audit) (*TenantKey, *Change, error)
	// SetTenantKeyMode changes the mode of the live key of (project, tenant, vendor) in place (same id),
	// with one change row of kind tenant_key; an unchanged mode writes nothing and answers a nil Change.
	SetTenantKeyMode(ctx context.Context, project, tenant, vendor string, mode TenantKeyMode, a Audit) (*TenantKey, *Change, error)
	// RevokeTenantKey revokes and shreds the live key of (project, tenant, vendor).
	RevokeTenantKey(ctx context.Context, project, tenant, vendor string, a Audit) (*TenantKey, *Change, error)
	// ListTenantKeys answers live keys, never their sealed bytes; tenant and vendor "" do not filter.
	ListTenantKeys(ctx context.Context, project, tenant, vendor string, limit int, cursor string) ([]TenantKey, string, error)
	// TenantKeyHealth answers the health of each key id over the calls since since.
	TenantKeyHealth(ctx context.Context, project string, ids []string, since time.Time) (map[string]KeyHealth, error)
}

// PickStore keeps stored picks. Embedded in Store.
type PickStore interface {
	// PutPick upserts p and writes one change row of kind pick. An unchanged pick writes nothing and answers a nil Change.
	PutPick(ctx context.Context, p Pick, a Audit) (*Pick, *Change, error)
	// DeletePick deletes the pick with p's project, operation, group, tenant and entity, with one change row.
	DeletePick(ctx context.Context, p Pick, a Audit) (*Pick, *Change, error)
	// ListPicks answers the project's picks that match f, and the cursor of the next page ("" for none).
	ListPicks(ctx context.Context, project string, f PickFilter) ([]Pick, string, error)
}

// KeyVerifier checks a key with its vendor when it is set.
type KeyVerifier interface {
	// Verify answers "ok" or "unverified", or an error wrapping ErrInvalid when the vendor refused the key.
	Verify(ctx context.Context, vendor VendorSpec, key string) (string, error)
}

// privacyRequest holds the adapters declared with DeclarePrivacyRequest.
var privacyRequest = struct {
	sync.RWMutex
	adapters map[string]bool
}{adapters: map[string]bool{}}

// DeclarePrivacyRequest records that adapter sends a "request" claim's fields (Target.Headers and
// Target.ExtraBody). Call it from an init function. Safe for concurrent use.
func DeclarePrivacyRequest(adapter string) {
	privacyRequest.Lock()
	defer privacyRequest.Unlock()
	privacyRequest.adapters[adapter] = true
}

// SendsPrivacyRequest reports whether adapter was declared.
func SendsPrivacyRequest(adapter string) bool {
	privacyRequest.RLock()
	defer privacyRequest.RUnlock()
	return privacyRequest.adapters[adapter]
}

// validatePrivacyNeed and validateVendorPrivacy check the shape of a requirement and of claims. Task 02
// fills them; until then they add nothing.
func validatePrivacyNeed(p *problems, field string, n *PrivacyNeed) {}

func validateVendorPrivacy(p *problems, field string, v *VendorPrivacy) {}
