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
	"unicode/utf8"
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

// CheckKeyMode refuses, with ErrInvalid, a mode other than fallback and exclusive (and "" unless allowEmpty). The
// tenant key routes and the store both check a mode with it.
func CheckKeyMode(m TenantKeyMode, allowEmpty bool) error {
	if m == KeyModeFallback || m == KeyModeExclusive || (allowEmpty && m == "") {
		return nil
	}
	return Errorf(ErrInvalid, "mode must be fallback or exclusive, not %q", cutBytes(string(m), 64))
}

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

// TenantKeyChangeJSON is what a tenant key's change row holds: never the key or its sealed bytes. The store writes
// it, and a dry run answers the change it would write with it.
func TenantKeyChangeJSON(k TenantKey) []byte {
	b, _ := json.Marshal(struct {
		ID       string         `json:"id"`
		Tenant   string         `json:"tenant"`
		Vendor   string         `json:"vendor"`
		Hint     string         `json:"hint"`
		Verified string         `json:"verified"`
		Mode     TenantKeyMode  `json:"mode"`
		Privacy  *VendorPrivacy `json:"privacy,omitempty"`
	}{k.ID, k.Tenant, k.Vendor, k.Hint, k.Verified, k.Mode, k.Privacy})
	return b
}

// TenantKeyState is what the call path's tenant key check reads of one key in the database: whether it is still
// live, and for a key revoked by a replace, the live key of the same project, tenant and vendor that replaced it,
// Sealed included, so a process that has not reloaded yet runs the call on the new key rather than on none.
type TenantKeyState struct {
	Live bool
	Next *TenantKey // nil when the key is live, or when no live key replaced it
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
	// rate limits: when above 0, the answer carries Retry-After (whole seconds, at least 1) and
	// x-should-retry: true, since bobr held the call back and no vendor saw it.
	RetryAfter time.Duration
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

// GrantTenantData lets a key below admin delete a tenant's data and its sessions' scores. A key bound to a tenant
// cannot carry it.
const GrantTenantData = "tenant_data"

// HasGrant reports whether p's key carries grant.
func HasGrant(p Principal, grant string) bool {
	return slices.Contains(p.Grants, grant)
}

const (
	MaxTenantKeys     = 10000 // live tenant keys per project
	MaxPicks          = 10000 // stored picks per project
	MaxPickModels     = 50    // models per allow-list
	MaxPrivacyItems   = 16    // items in one X-Bobr-Privacy
	MaxPrivacyRegions = 16    // regions per vendor, route entry, key or requirement
	MaxTenantKeyBytes = 4096  // printable ASCII
)

// ValidTenant reports whether s is a tenant or an entity a call can carry: at most 256 bytes of valid UTF-8, with no
// control character (below 0x20, or 0x7f) and no space at either end, since a call trims X-Bobr-Tenant and
// X-Bobr-Entity. Every write that stores one checks it, so no object is stored for a tenant no call can name.
// "" is valid (none): each caller says whether one is required.
func ValidTenant(s string) bool {
	return len(s) <= 256 && utf8.ValidString(s) && s == strings.TrimSpace(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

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
	// TenantKeyStates answers the state of each of these key ids, by id, in one query on the key check's own
	// connections; an id no key has is not in the map. The call path asks it before it sends on a tenant key.
	TenantKeyStates(ctx context.Context, ids []string) (map[string]TenantKeyState, error)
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

// validatePrivacyNeed checks the shape of a requirement: at most MaxPrivacyRegions regions, each a region label
// and not none.
func validatePrivacyNeed(p *problems, field string, n *PrivacyNeed) {
	validateRegions(p, field+".regions", n.Regions)
}

// validateVendorPrivacy checks the shape of claims: each level "", account or request; an account claim with its
// evidence; a request claim with the fields to send, under names that cannot replace the key or bobr's headers.
func validateVendorPrivacy(p *problems, field string, v *VendorPrivacy) {
	for _, c := range []struct {
		name  string
		level PrivacyLevel
	}{{"zdr", v.ZDR}, {"no_training", v.NoTraining}} {
		switch c.level {
		case PrivacyNone, PrivacyAccount, PrivacyRequest:
		default:
			p.add(field+"."+c.name, "must be empty, account or request, got %q", cutBytes(string(c.level), 64))
		}
	}
	if (v.ZDR == PrivacyAccount || v.NoTraining == PrivacyAccount) && strings.TrimSpace(v.Evidence) == "" {
		p.add(field+".evidence", "is required when a claim is account: name the source and the date checked, "+
			"such as a contract and its section, or say it is assumed and not proven")
	}
	if !plainValue(v.Evidence, maxEvidenceBytes, true) {
		p.add(field+".evidence", "must be at most %d bytes of valid UTF-8, with no control characters but tab", maxEvidenceBytes)
	}
	validateRegions(p, field+".regions", v.Regions)
	if (v.ZDR == PrivacyRequest || v.NoTraining == PrivacyRequest) && (v.Request == nil || len(v.Request.Headers)+len(v.Request.Body) == 0) {
		p.add(field+".request", "needs at least one header or body field when a claim is request")
	}
	if v.Request == nil {
		return
	}
	for _, name := range sortedKeys(v.Request.Headers) {
		value := v.Request.Headers[name]
		switch {
		case !validHeaderName(name):
			p.add(field+".request.headers", "%q is not an HTTP header name", cutBytes(name, 64))
		case reservedRequestHeader(name):
			p.add(field+".request.headers", "must not set %s: it carries the key or is set by bobr", name)
		case !plainValue(value, maxEvidenceBytes, false):
			p.add(field+".request.headers", "the value of %s must be at most %d bytes of plain text", name, maxEvidenceBytes)
		}
	}
	for _, key := range sortedKeys(v.Request.Body) {
		switch {
		case key == "":
			p.add(field+".request.body", "a field name must not be empty")
		case !json.Valid(v.Request.Body[key]):
			p.add(field+".request.body", "the value of %q is not valid JSON", cutBytes(key, 64))
		}
	}
}
