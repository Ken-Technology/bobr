// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// The inbox: one list of what needs a person's decision, and of what bobr did on its own. Some items are stored
// (what the catalog detected upstream, and what it applied); the rest are derived on read from the tables that
// already hold them (alerts, budgets, eval runs, the review queue) and stored only once a person dismisses one.

// Inbox kinds. An item's kind decides its group, its key's form and the actions it offers.
const (
	InboxPriceChange   = "price_change"   // a vendor's price for a model in use changed
	InboxNewVersion    = "new_version"    // a vendor lists a newer version of a model in use
	InboxNewModel      = "new_model"      // a vendor lists a model it did not list before
	InboxLimitsChange  = "limits_change"  // a model's context window, max output or features changed
	InboxRetiring      = "retiring"       // a model in use retires on a known date
	InboxGone          = "gone"           // a vendor no longer lists a model in use
	InboxCatalogReview = "catalog_review" // an open item of the catalog's review queue
	InboxFamilyMove    = "family_move"    // a family set to follow the latest version moved on its own
	InboxSourceFailing = "source_failing" // a catalog source or a vendor's list keeps failing
	InboxVendorKey     = "vendor_key"     // a vendor answers bobr's calls with an authentication error
	InboxPriceDrift    = "price_drift"    // what a vendor reports it charged drifts from its list price
	InboxBudget        = "budget"         // a budget is near or over its limit
	InboxAlert         = "alert"          // an alert is firing
	InboxEvalGate      = "eval_gate"      // an eval run's gate is undecided
	InboxJudgeLabels   = "judge_labels"   // a judge needs more labels before it can gate
	InboxThinkingLevel = "thinking_level" // an operation asks for a thinking level its model does not take
)

// InboxKinds is every kind, in the order the API documents them.
var InboxKinds = []string{InboxPriceChange, InboxNewVersion, InboxNewModel, InboxLimitsChange, InboxRetiring, InboxGone,
	InboxCatalogReview, InboxFamilyMove, InboxSourceFailing, InboxVendorKey, InboxPriceDrift, InboxBudget, InboxAlert,
	InboxEvalGate, InboxJudgeLabels, InboxThinkingLevel}

// Inbox groups: the tabs of the inbox.
const (
	InboxGroupModels  = "models"
	InboxGroupVendors = "vendors"
	InboxGroupSpend   = "spend"
	InboxGroupQuality = "quality"
	InboxGroupConfig  = "config"
)

var inboxGroups = map[string]string{
	InboxPriceChange: InboxGroupModels, InboxNewVersion: InboxGroupModels, InboxLimitsChange: InboxGroupModels,
	InboxRetiring: InboxGroupModels, InboxGone: InboxGroupModels, InboxCatalogReview: InboxGroupModels,
	InboxFamilyMove: InboxGroupModels,
	InboxNewModel:   InboxGroupVendors, InboxSourceFailing: InboxGroupVendors, InboxVendorKey: InboxGroupVendors,
	InboxPriceDrift: InboxGroupSpend, InboxBudget: InboxGroupSpend,
	InboxAlert: InboxGroupQuality, InboxEvalGate: InboxGroupQuality, InboxJudgeLabels: InboxGroupQuality,
	InboxThinkingLevel: InboxGroupConfig,
}

// InboxGroupOf is a kind's group; "" for a kind bobr does not know.
func InboxGroupOf(kind string) string { return inboxGroups[kind] }

// Inbox states. A person sees three: open (needs you), auto_applied (applied automatically) and dismissed.
// applied is an item a person applied from the inbox; undone is an automatic apply a person undid.
const (
	InboxOpen        = "open"
	InboxAutoApplied = "auto_applied"
	InboxApplied     = "applied"
	InboxDismissed   = "dismissed"
	InboxUndone      = "undone"
)

// InboxStates is every state.
var InboxStates = []string{InboxOpen, InboxAutoApplied, InboxApplied, InboxDismissed, InboxUndone}

// InboxClosedByBobr is not a state. CountInboxOutcomes counts under it the dismissed items with no resolver: the ones
// bobr closed itself, because the change no longer asks anything (a model already sends the id, a newer change
// replaced it).
const InboxClosedByBobr = "closed_by_bobr"

// Inbox actions, as an item lists them; the first is the main one. The server carries out apply_price,
// follow_price, add_model, apply_limits and undo (POST /admin/v1/inbox/act) and dismiss (POST /admin/v1/inbox/dismiss); the web
// app carries out review_switch (opens Replace with the new version chosen), open (opens the subject) and
// fix_levels (opens a dialog that writes, for each setting whose model lacks its thinking level, the nearest level that
// model takes, or none for a model with no thinking control).
const (
	InboxActApplyPrice   = "apply_price"
	InboxActFollowPrice  = "follow_price"
	InboxActAddModel     = "add_model"
	InboxActApplyLimits  = "apply_limits"
	InboxActUndo         = "undo"
	InboxActDismiss      = "dismiss"
	InboxActReviewSwitch = "review_switch"
	InboxActOpen         = "open"
	InboxActFixLevels    = "fix_levels"

	// The server: runs a held catalog source once without its guards and accepts its guard items.
	InboxActReleaseSource = "release_source"
)

// InboxRef names one object an item is about or touches. Kind is operation, model, vendor, family, budget, alert,
// judge, eval_run, source, group, variant, override, settings or rate_limit.
type InboxRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// InboxChange is one field an item changes, before and after, as a person reads them ("128000", "200000").
type InboxChange struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// InboxImpact is what an item would touch: the operations whose model it changes, and last week's calls at that
// model and vendor, priced as billed and at the new price. A cost is nil when a call's price is unknown.
type InboxImpact struct {
	Operations   int      `json:"operations"`
	Calls7d      int64    `json:"calls_7d"`
	CostUSD7d    *float64 `json:"cost_usd_7d"`
	NewCostUSD7d *float64 `json:"new_cost_usd_7d"`
}

// InboxItem is one item of the inbox, as the API answers it. ID is its key, stable for the life of the item.
type InboxItem struct {
	ID      string     `json:"id"`
	Kind    string     `json:"kind"`
	Group   string     `json:"group"`
	State   string     `json:"state"`
	Title   string     `json:"title"`           // one plain sentence
	Lines   []string   `json:"lines,omitempty"` // more sentences under the title, one line each
	Subject InboxRef   `json:"subject"`         // what the item is about
	Touches []InboxRef `json:"touches"`         // what acting on it would change; never nil
	Actions []string   `json:"actions"`         // never nil; the first is the main one

	Guess          bool          `json:"guess,omitempty"`           // bobr guessed (a newer version found by its name)
	Vendor         string        `json:"vendor,omitempty"`          // the vendor it is about
	Model          string        `json:"model,omitempty"`           // the registry model it is about
	NewModel       string        `json:"new_model,omitempty"`       // the registry model it added, once added
	VendorModel    string        `json:"vendor_model,omitempty"`    // the vendor's id it is about
	PriceConfirmed *bool         `json:"price_confirmed,omitempty"` // false: the price was copied and no catalog lists it yet
	PriceBefore    *Price        `json:"price_before,omitempty"`
	PriceAfter     *Price        `json:"price_after,omitempty"`
	SetByHand      bool          `json:"set_by_hand,omitempty"` // the price it changes was set by a person
	Due            string        `json:"due,omitempty"`         // YYYY-MM-DD: when it takes effect (a retirement)
	Changes        []InboxChange `json:"changes,omitempty"`
	Impact         *InboxImpact  `json:"impact,omitempty"`

	ChangeIDs  []int64   `json:"change_ids,omitempty"` // the audited changes that applied it
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	ResolvedBy string    `json:"resolved_by,omitempty"` // who applied, dismissed or undid it; "" for bobr
}

// InboxQuery selects stored items. A nil list selects every value.
type InboxQuery struct {
	Project string
	States  []string
	Kinds   []string
	Keys    []string
	Model   string    // the item's model; "": any
	Vendor  string    // the item's vendor; "": any
	Since   time.Time // updated at or after; zero: any time
	Limit   int       // 0, or more than 1000: 1000
}

// UpstreamVendorSeen is a vendor and the newest upstream change bobr stored about it: the newest inbox item of the
// kinds a rule governs that names the vendor, in any state. The LastChange fields are zero when it has none.
type UpstreamVendorSeen struct {
	Vendor               string    `json:"vendor"`
	LastChangeAt         time.Time `json:"last_change_at,omitzero"`           // when bobr saw it: the item's created_at
	LastChangeKind       string    `json:"last_change_kind,omitempty"`        // price_change, new_version, new_model or limits_change
	LastChangeState      string    `json:"last_change_state,omitempty"`       // the item's state
	LastChangeTitle      string    `json:"last_change_title,omitempty"`       // the item's sentence
	LastChangeResolvedBy string    `json:"last_change_resolved_by,omitempty"` // who applied, dismissed or undid it; "" while open, and when bobr applied or closed it
}

// InboxMove moves stored items to another state, all or none.
type InboxMove struct {
	Project   string
	Keys      []string
	From      []string // the states a row may be in; nil: any
	To        string
	By        string    // who moved them; "" for bobr
	ChangeIDs []int64   // nil keeps the rows' change ids
	NewModel  string    // "" keeps the item's new_model
	At        time.Time // zero: now
}

// InboxLock is the name of project's inbox lock (Store.TryLock). Every write of the inbox service holds it from its
// first read to its last store call; the catalog holds it while it dismisses stale price items.
func InboxLock(project string) string { return "inbox:" + project }

// InboxDismissal is one dismissal or restore, written in one transaction.
type InboxDismissal struct {
	Move   []string    // stored rows that move From -> To
	Add    []InboxItem // frozen copies of derived items, stored in To
	Delete []string    // stored rows in From that are deleted (restored derived items)
	From   string
	To     string
	By     string    // the resolver stamped on every moved or added row; "" for bobr or a restore
	At     time.Time // updated_at of every moved or added row; zero: now
}

// InboxStore keeps the stored inbox items.
type InboxStore interface {
	// AddInboxItem stores it under (project, it.ID) when no row has that key, and answers the stored item and true.
	// When a row has the key, whatever its state, it changes nothing and answers that row's item and false: a key
	// dismissed or undone never opens again. State "" stores open; a zero CreatedAt stores now; Group is filled from
	// Kind; nil Touches and Actions store empty. A kind outside InboxKinds, an empty ID or an empty Title is ErrInvalid.
	AddInboxItem(ctx context.Context, project string, it InboxItem) (InboxItem, bool, error)
	// ListInboxItems lists stored items, the most recently updated first.
	ListInboxItems(ctx context.Context, q InboxQuery) ([]InboxItem, error)
	// LatestVendorChanges answers, for each vendor the project's stored items of kinds name, the newest of them by
	// created_at (the highest row id breaks a tie), in any state, ordered by vendor. An item with no vendor is left
	// out; no kinds is no rows.
	LatestVendorChanges(ctx context.Context, project string, kinds []string) ([]UpstreamVendorSeen, error)
	// MoveInboxItems moves the rows of m.Keys to m.To and answers them, in m.Keys order. All or none: a key with no
	// row is ErrNotFound and a row in no state of m.From is ErrConflict, each naming the key, and nothing moves.
	MoveInboxItems(ctx context.Context, m InboxMove) ([]InboxItem, error)
	// DeleteInboxItems removes the rows of keys; a key with no row is skipped.
	DeleteInboxItems(ctx context.Context, project string, keys []string) error
	// CountInboxItems counts the project's rows updated at or after since, by kind, then state.
	CountInboxItems(ctx context.Context, project string, since time.Time) (map[string]map[string]int, error)
	// CountInboxOutcomes is CountInboxItems with each dismissed row that has no resolver counted under
	// InboxClosedByBobr instead of InboxDismissed.
	CountInboxOutcomes(ctx context.Context, project string, since time.Time) (map[string]map[string]int, error)
	// ApplyInboxDismissal writes d in one transaction and answers the rows of Move and Add as they are after it and
	// the rows of Delete as they were, in no set order. All or none: a Move or Delete key with no row is ErrNotFound,
	// one in a state other than From is ErrConflict, an Add key whose row exists in a state other than To is
	// ErrConflict, each naming the key, and then nothing changes. An Add whose row already exists in To is stamped
	// as a moved row is. An Add with no ID, no Title or an unknown kind is ErrInvalid.
	ApplyInboxDismissal(ctx context.Context, project string, d InboxDismissal) ([]InboxItem, error)
}
