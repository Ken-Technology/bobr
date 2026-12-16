// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// ValidIdentity reports whether s is a catalog identity or catalog family: "<lab>/<name>", the lab a ValidName,
// the name 1 to 200 bytes of ASCII letters, digits and . _ - : + @ that starts with a letter or digit (so never
// "." or ".."), at most 256 bytes in all.
func ValidIdentity(s string) bool {
	if len(s) > 256 {
		return false
	}
	lab, name, ok := strings.Cut(s, "/")
	if !ok || !ValidName(lab) || len(name) == 0 || len(name) > 200 {
		return false
	}
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && strings.IndexByte("._-:+@", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// CatalogModel is one identity: a model as the public knows it, the same on every vendor.
type CatalogModel struct {
	ID               string          `json:"id"` // "<lab>/<name>", such as "acme/swift-3"
	Lab              string          `json:"lab"`
	Name             string          `json:"name"`                       // the model id inside its lab: "swift-3"
	Family           string          `json:"family,omitempty"`           // its catalog family, "<lab>/<line>"
	ReleaseDate      string          `json:"release_date,omitempty"`     // YYYY-MM-DD
	KnowledgeCutoff  string          `json:"knowledge_cutoff,omitempty"` // YYYY-MM or YYYY-MM-DD
	Status           string          `json:"status"`                     // ga, preview, deprecated or retired
	OpenWeights      bool            `json:"open_weights,omitempty"`
	InputModalities  []string        `json:"input_modalities,omitempty"` // text, image, audio, video, pdf
	OutputModalities []string        `json:"output_modalities,omitempty"`
	ContextWindow    int             `json:"context_window,omitempty"`
	MaxInput         int             `json:"max_input,omitempty"`
	MaxOutput        int             `json:"max_output,omitempty"`
	Facts            json.RawMessage `json:"facts,omitempty"` // what a source said that has no column, as a JSON object
	Source           string          `json:"source"`          // the source that created it: seed, modelsdev or file
	FirstSeenRun     int64           `json:"first_seen_run,omitempty"`
	LastSeenRun      int64           `json:"last_seen_run,omitempty"`
	UpdatedRun       int64           `json:"updated_run,omitempty"`
}

// Offer is one provider's exact id for an identity.
type Offer struct {
	Provider      string       `json:"provider"`            // the catalog provider, such as "demo-a"
	ProviderModel string       `json:"provider_model"`      // the exact id that provider uses
	ModelID       string       `json:"model_id"`            // the identity; "" when no source linked it
	LinkedBy      string       `json:"linked_by,omitempty"` // person, file, modelsdev or vendor (the provider's own canonical id)
	Price         Price        `json:"price,omitzero"`      // USD per million tokens
	ContextWindow int          `json:"context_window,omitempty"`
	MaxOutput     int          `json:"max_output,omitempty"`
	Capabilities  Capabilities `json:"capabilities,omitzero"`
	Quantization  string       `json:"quantization,omitempty"`
	Status        string       `json:"status,omitempty"`        // ga, preview, deprecated or retired
	DeprecatedAt  string       `json:"deprecated_at,omitempty"` // YYYY-MM-DD
	RetiresAt     string       `json:"retires_at,omitempty"`    // YYYY-MM-DD
	Successor     string       `json:"successor,omitempty"`     // an identity
	SourceURL     string       `json:"source_url,omitempty"`
	FetchedAt     time.Time    `json:"fetched_at"`
	FirstSeenRun  int64        `json:"first_seen_run,omitempty"`
	LastSeenRun   int64        `json:"last_seen_run,omitempty"`
}

// CatalogFamily is a catalog family and its members, oldest release first.
type CatalogFamily struct {
	ID      string         `json:"id"` // "<lab>/<line>"
	Lab     string         `json:"lab"`
	Members []CatalogModel `json:"members"`
}

// SourceState is a source's fetch state. It is kept apart from the catalog_source object, so a fetch writes no change row.
type SourceState struct {
	Name         string    `json:"name"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	LastRun      int64     `json:"last_run,omitempty"`
	LastOKRun    int64     `json:"last_ok_run,omitempty"`
	LastOKAt     time.Time `json:"last_ok_at,omitzero"`
	Failures     int       `json:"failures"` // failed runs in a row
	LastError    string    `json:"last_error,omitempty"`
}

// CatalogRun is one fetch of one source.
type CatalogRun struct {
	ID            int64          `json:"id"`
	Source        string         `json:"source"`
	Project       string         `json:"project"` // "" for a server source
	StartedAt     time.Time      `json:"started_at"`
	FinishedAt    time.Time      `json:"finished_at,omitzero"`
	Status        string         `json:"status"`                   // running, ok, failed, guarded, dry_run or not_modified
	PayloadSHA256 string         `json:"payload_sha256,omitempty"` // of the bytes fetched
	Counts        map[string]int `json:"counts,omitempty"`         // models, offers, models_created, models_changed, offers_created, offers_changed, missing, listings, matched, unmatched
	Error         string         `json:"error,omitempty"`
}

// SourceBatch is what one fetch of one source gives, translated. A source only fetches and translates; the runner
// validates, matches, diffs, guards and writes.
type SourceBatch struct {
	Models        []CatalogModel           // identities; kept only from a source that creates them (seed, modelsdev, file)
	Offers        []Offer                  // offers; ModelID is a link only from a source that creates identities
	AttachOnly    bool                     // litellm, openrouter, vercel: fill empty fields of rows that exist, compare prices, create and link nothing, write no price except PriceProvider's
	PriceProvider string                   // an attach-only batch that writes the price of the stored offers of this provider only (openrouter: its own), marked source listing
	Listed        map[string][]ListedModel // vendors: what each vendor of the project lists, by vendor name
	Failed        map[string]string        // vendors: vendors whose list call failed, with the error; their listings are left as they are
	NotModified   bool                     // the source answered 304
	ETag          string
	LastModified  string
	SHA256        string // hex SHA-256 of the bytes fetched
	URL           string // where it was read
}

// CatalogChange is one field a run changed.
type CatalogChange struct {
	RunID   int64           `json:"run_id"`
	Subject string          `json:"subject"` // model:<identity> or offer:<provider>/<provider_model>
	Field   string          `json:"field"`   // a dotted path such as price.input; "*" for a row the run created
	Before  json.RawMessage `json:"before"`  // null for a created row
	After   json.RawMessage `json:"after"`
}

// CatalogDiff is a set of catalog changes: one run's, or every change since a time.
type CatalogDiff struct {
	Changes   []CatalogChange `json:"changes"`
	Missing   []string        `json:"missing,omitempty"`   // subjects the source's last good run had and this batch lacks; kept, never deleted
	Conflicts []ReviewItem    `json:"conflicts,omitempty"` // offers two sources link to two identities (kind conflict), not stored yet

	// Unattached counts the rows an attach-only batch names that do not exist; nothing is created for them.
	// A run's counts carry it as unattached.
	Unattached int `json:"-"`
}

// ListedModel is one entry of a vendor's model list.
type ListedModel struct {
	ID           string // the id a route sends
	BaseID       string // the id the match rules read, when it differs from ID (a deployment's base model)
	Status       string
	DeprecatedAt string // YYYY-MM-DD
	RetiresAt    string // YYYY-MM-DD
	Successor    string // the vendor's id of its successor
	Canonical    string // the vendor's own canonical id of the entry, when it is an identity (<lab>/<model>)
}

// Listing is one id a vendor of the project lists, and the identity it matched.
type Listing struct {
	Project     string          `json:"project"`
	Vendor      string          `json:"vendor"`
	VendorModel string          `json:"vendor_model"`         // the id the vendor lists and a route sends
	BaseID      string          `json:"base_id,omitempty"`    // the id the rules matched, when it differs
	ModelID     string          `json:"model_id"`             // the identity; "" when unmatched
	MatchedBy   string          `json:"matched_by,omitempty"` // person, offer or template
	Facts       json.RawMessage `json:"facts,omitempty"`      // the lister's lifecycle fields: status, deprecated_at, retires_at, successor
	FirstSeen   time.Time       `json:"first_seen"`
	LastSeen    time.Time       `json:"last_seen"`
	Missed      int             `json:"missed"` // lists in a row that left it out
	GoneSince   time.Time       `json:"gone_since,omitzero"`
	GoneReason  string          `json:"gone_reason,omitempty"` // listing or ledger
}

// ReviewItem is something bobr would not decide alone. One open item per project, kind and subject.
type ReviewItem struct {
	ID         int64           `json:"id"`
	Project    string          `json:"project"` // "" for an item about shared catalog data
	Kind       string          `json:"kind"`    // unmatched, conflict, tie, hold, probe or guard
	Subject    string          `json:"subject"`
	Details    json.RawMessage `json:"details,omitempty"` // a JSON object; "reason" and, for unmatched, "suggestions"
	Status     string          `json:"status"`            // open, accepted, rejected or closed (bobr closed it)
	OpenedAt   time.Time       `json:"opened_at"`
	ResolvedAt time.Time       `json:"resolved_at,omitzero"`
	ResolvedBy string          `json:"resolved_by,omitempty"`
	Reason     string          `json:"reason,omitempty"`
	Sentence   string          `json:"sentence,omitempty"` // the list's answer only, never stored: the inbox's sentence for the item
	Routed     *bool           `json:"routed,omitempty"`   // the list's answer only, unmatched items: whether a route of the caller's project sends the id
}

// Move is one family switch.
type Move struct {
	ID            int64           `json:"id"`
	Project       string          `json:"project"`
	Family        string          `json:"family"`
	ChangeID      int64           `json:"change_id"` // the family write's change row
	FromModel     string          `json:"from_model"`
	ToModel       string          `json:"to_model"`
	ToCatalog     string          `json:"to_catalog"`     // the identity moved to
	Trigger       string          `json:"trigger"`        // catalog or person
	TemplateRoute []Tier          `json:"template_route"` // the old model's route, for catch-up
	Predicted     Estimate        `json:"predicted"`
	Measured      json.RawMessage `json:"measured"`    // null until the 7-day measure
	MeasuredAt    *time.Time      `json:"measured_at"` // null until then
	Evals         []CompareResult `json:"evals"`       // the eval runs the move started
	Status        string          `json:"status"`      // moved or reverted
	CreatedAt     time.Time       `json:"created_at"`
}

// Notice is one message to a person, with its delivery per channel. It never holds call text.
type Notice struct {
	ID            int64                     `json:"id"`
	Project       string                    `json:"project"`
	Type          string                    `json:"type"`    // family.moved, family.reverted, family.waiting, family.held, family.eval_reported, family.measured, price.changed, price.drift, model.retiring, model.gone, catalog.guarded, catalog.stale, review.opened
	Subject       string                    `json:"subject"` // <kind>:<name>: family:swift, model:swift-2, source:demo, run:41
	Text          string                    `json:"text"`
	Data          json.RawMessage           `json:"data,omitempty"`
	CreatedAt     time.Time                 `json:"created_at"`
	Delivery      string                    `json:"delivery"` // off (no channel), pending, sent (every channel took it) or failed (every channel is done, one failed)
	Deliveries    map[string]NoticeDelivery `json:"deliveries,omitempty"`
	NextAttemptAt time.Time                 `json:"next_attempt_at,omitzero"` // the earliest retry of a pending channel
}

// NoticeDelivery is a notice's delivery to one channel.
type NoticeDelivery struct {
	State     string    `json:"state"` // pending, sent or failed
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error,omitempty"`
	SentAt    time.Time `json:"sent_at,omitzero"`
}

// MoveMessage is everything the family.moved text shows. It is that notice's data.
type MoveMessage struct {
	MoveID    int64             `json:"move_id"`
	Family    string            `json:"family"`
	From      string            `json:"from"`     // the old model
	To        string            `json:"to"`       // the new model
	Identity  string            `json:"identity"` // the new model's identity
	Released  string            `json:"released,omitempty"`
	Trigger   string            `json:"trigger"`           // catalog or person
	ServedBy  []VendorSince     `json:"served_by"`         // route vendors that serve it, in route order
	NotYet    []string          `json:"not_yet,omitempty"` // route vendors that do not serve it yet
	Prices    []PriceLine       `json:"prices"`
	Predicted Estimate          `json:"predicted"`
	Moved     []string          `json:"moved"`            // operations that follow the family
	Pinned    map[string]string `json:"pinned,omitempty"` // operation to the family model it names
	Evals     []string          `json:"evals,omitempty"`  // one line per operation, from the after-move hooks
}

// VendorSince is a vendor and the time it first listed a model.
type VendorSince struct {
	Vendor string    `json:"vendor"`
	Since  time.Time `json:"since"`
}

// PriceLine is one vendor's old and new price in a move.
type PriceLine struct {
	Vendor  string `json:"vendor"`
	Old     Price  `json:"old"`
	New     Price  `json:"new"`
	Unknown bool   `json:"unknown,omitempty"` // the new price is carried from the old model, not known
}

// Estimate is the expected monthly change of moving calls from one model to another, from the ledger.
type Estimate struct {
	From            string   `json:"from"`
	To              string   `json:"to"`
	DeltaMonthlyUSD *float64 `json:"delta_monthly_usd"` // null when unknown
	DeltaPercent    *float64 `json:"delta_percent"`     // null when unknown or the old cost is 0
	OldMonthlyUSD   float64  `json:"old_monthly_usd"`
	NewMonthlyUSD   float64  `json:"new_monthly_usd"`
	Calls           int64    `json:"calls"` // operator-paid calls in the window
	Days            int      `json:"days"`  // the window, 1 to 30
	Operations      int      `json:"operations"`
	TenantCalls     int64    `json:"tenant_calls"`      // calls on a tenant's own key, left out
	Basis           string   `json:"basis,omitempty"`   // "20 calls over 1 day on 1 operation"
	Unknown         string   `json:"unknown,omitempty"` // why the change is unknown
	Notes           []string `json:"notes,omitempty"`   // assumptions, such as a vendor priced at another's price
}

// EstimateQuery asks for an Estimate.
type EstimateQuery struct {
	Project  string
	From     string     // a model of the project
	To       string     // a model of the project
	FromSpec *ModelSpec // when set, used instead of the snapshot's model From
	ToSpec   *ModelSpec // when set, used instead of the snapshot's model To
	Family   string     // "" means every production row on From; else only rows whose family is Family
}

// UsageQuery picks production call rows for UsageSums.
type UsageQuery struct {
	Project string
	Model   string
	Family  string // "" means any
	Since   time.Time
	Until   time.Time
	ByLane  bool // one sum per lane too (UsageSum.Lane); false sums every lane into one
}

// UsageSum is a sum of call rows, grouped as the reading method says.
type UsageSum struct {
	Operation            string
	Vendor               string
	Model                string
	ModelVersion         int64
	Payer                string // operator or tenant
	Lane                 string // the calls' lane (LaneSync, LaneFlex, LaneBatch) when the query asked ByLane; else ""
	Calls                int64
	InputTokens          int64
	CacheReadTokens      int64
	CacheWriteTokens     int64
	CacheWriteLongTokens int64
	ReasoningTokens      int64
	OutputTokens         int64
	Units                float64
	VendorCostUSD        float64   // the vendor-reported cost, where rows have one
	CostUSD              float64   // the summed cost_usd of the rows
	First                time.Time // the oldest row in the sum
}

// UnavailableStreak is the run of newest attempts on one vendor and vendor model that failed with kind unavailable.
type UnavailableStreak struct {
	Vendor      string
	VendorModel string
	Attempts    int // unavailable attempts in a row, newest first
	Calls       int // distinct calls among them
	First       time.Time
	Last        time.Time
}

// FamilyStatus is where a family stands.
type FamilyStatus struct {
	Name          string      `json:"name"`
	CatalogFamily string      `json:"catalog_family"`
	Follow        string      `json:"follow"`
	Current       string      `json:"current"`
	NewestServed  string      `json:"newest_served"` // the identity of the newest member a route vendor serves; "" when none
	Waiting       *FamilyWait `json:"waiting"`       // null when nothing waits
	Skipped       []string    `json:"skipped"`       // identities the family moved to before, which it never moves to by itself
}

// FamilyWait is a newer member the family does not move to yet, and why.
type FamilyWait struct {
	Model  string `json:"model"` // an identity
	Reason string `json:"reason"`
}

// CompareRequest asks the evals workstream to compare two models on an operation's default suite, both applied
// to the stable variant's settings.
type CompareRequest struct {
	Project   string
	Operation string
	From      string // the old model, run as model:<From>
	To        string // the new model, run as model:<To>
	Family    string
	MoveID    int64
	MaxCapUSD float64 // the most the run may spend: the evaluator gives the run the smaller of its own cap and this; 0: its own cap
}

// CompareResult is a comparison's state, and its scores once it is done.
type CompareResult struct {
	ID        string      `json:"id"`
	Operation string      `json:"operation"`
	Cases     int         `json:"cases"`
	CapUSD    float64     `json:"cap_usd"`
	Done      bool        `json:"done"`
	Error     string      `json:"error,omitempty"`
	From      CompareSide `json:"from"`
	To        CompareSide `json:"to"`
	SpendUSD  float64     `json:"spend_usd"`
	Gate      string      `json:"gate,omitempty"` // the evals gate's answer, when it gave one
}

// CompareSide is one model's result in a comparison.
type CompareSide struct {
	Model          string  `json:"model"`
	Score          float64 `json:"score"`
	ScoreLow       float64 `json:"score_low"`
	ScoreHigh      float64 `json:"score_high"`
	CostPerCallUSD float64 `json:"cost_per_call_usd"`
	P50LatencyMS   int64   `json:"p50_latency_ms"`
}

// CatalogQuery searches identities.
type CatalogQuery struct {
	Q, Lab, Family, Provider, Status string
	Limit                            int    // 0 means 50, at most 500
	Cursor                           string // the last page's next cursor
}

// HistoryQuery picks catalog history rows.
type HistoryQuery struct {
	RunID    int64     // only this run's rows, when set
	AfterRun int64     // only rows of runs after this one, when set
	Since    time.Time // only rows of runs started at or after this time, when set
	Limit    int       // 0 means 500, at most 5000
}

// ReviewQuery picks review items: the project's and the server's ("" project).
type ReviewQuery struct {
	Project string
	ID      int64  // one item, when set
	Status  string // "" means open, "all" any status
	Kind    string // "" means any
	All     bool   // every item that matches: no cap of 500 (the inbox counts the whole queue)
}

// NoticeQuery picks notices, newest first.
type NoticeQuery struct {
	Project  string
	Type     string    // "" means any
	Since    time.Time // when set, only notices made at or after it
	BeforeID int64     // a page's cursor: only notices with a lower id
	Limit    int       // 0 means 50, at most 500
}

// CatalogStore is the catalog's store: the shared catalog (project "") and each project's listings, review
// items, moves and notices. No method is called on the call path.
type CatalogStore interface {
	// Sources and runs.
	GetSourceState(ctx context.Context, name string) (SourceState, error) // a source never run answers SourceState{Name: name}
	PutSourceState(ctx context.Context, st SourceState) error
	StartRun(ctx context.Context, source, project string, at time.Time) (CatalogRun, error)                // status running
	FinishRun(ctx context.Context, run CatalogRun) error                                                   // finished_at, status, payload_sha256, counts, error
	ListRuns(ctx context.Context, source, project string, beforeID int64, limit int) ([]CatalogRun, error) // server runs and the project's, newest first
	GetRun(ctx context.Context, id int64) (CatalogRun, error)
	OldestProject(ctx context.Context) (string, error) // the project created first: the default catalog admin project; ErrNotFound when none exists

	// The catalog. ApplyBatch diffs b against the stored rows and calls check with the diff inside one transaction;
	// a non-nil error from check rolls back and is returned with the diff. Nothing is ever deleted.
	ApplyBatch(ctx context.Context, run CatalogRun, b SourceBatch, check func(CatalogDiff) error) (CatalogDiff, error)
	GetCatalogModel(ctx context.Context, id string) (CatalogModel, error)
	ListCatalogModels(ctx context.Context, q CatalogQuery) (models []CatalogModel, next string, err error)
	FamilyMembers(ctx context.Context, family string) ([]CatalogModel, error) // oldest release first, then by id
	OffersFor(ctx context.Context, provider, modelID string) ([]Offer, error) // "" means any; not both ""
	// SetOfferPrice writes an accepted held price to one offer and answers its changes; ErrConflict when the offer's
	// price is no longer stored, ErrNotFound when the offer does not exist.
	SetOfferPrice(ctx context.Context, runID int64, provider, providerModel string, stored, price Price) ([]CatalogChange, error)
	AddHistory(ctx context.Context, runID int64, changes []CatalogChange) error
	History(ctx context.Context, q HistoryQuery) ([]CatalogChange, error) // newest first
	CatalogCounts(ctx context.Context) (models, offers int64, err error)  // the shared catalog's identities and offers

	// Per project.
	PutListings(ctx context.Context, project, vendor string, listed []Listing, at time.Time) (gone []Listing, err error)
	ListListings(ctx context.Context, project, vendor string) ([]Listing, error) // vendor "" means every vendor
	MarkGone(ctx context.Context, project, vendor, vendorModel, reason string, at time.Time) (bool, error)
	ClearLedgerGone(ctx context.Context, project string) ([]Listing, error) // the ledger marks a later ok call answers, cleared
	AddReview(ctx context.Context, it ReviewItem) (ReviewItem, bool, error) // false: an open item with that project, kind and subject exists, or for kind unmatched a rejected one, and is returned
	ListReview(ctx context.Context, q ReviewQuery) ([]ReviewItem, error)
	CountOpenReview(ctx context.Context, projects []string, from, to time.Time) (map[string]int, error) // by kind; "" is the server
	ResolveReview(ctx context.Context, project string, id int64, status, by, reason string, at time.Time) (ReviewItem, error)
	AddMove(ctx context.Context, m Move) (Move, error)
	ListMoves(ctx context.Context, project, family string) ([]Move, error) // newest first
	UpdateMove(ctx context.Context, m Move) error                          // status, measured, measured_at, evals, by project and id
	DueMeasures(ctx context.Context, createdBefore time.Time, limit int) ([]Move, error)
	AddNotice(ctx context.Context, n Notice) (Notice, error)
	ListNotices(ctx context.Context, q NoticeQuery) ([]Notice, error)
	GetNotice(ctx context.Context, project string, id int64) (Notice, error)
	NextNotices(ctx context.Context, now time.Time, limit int) ([]Notice, error)
	MarkNotice(ctx context.Context, n Notice) error
	HasNotice(ctx context.Context, project, typ, subject string) (bool, error)

	// Ledger reads: token sums only, never call text.
	UsageSums(ctx context.Context, q UsageQuery) ([]UsageSum, error) // by operation, vendor and payer
	InputTokenP99(ctx context.Context, project, family string, since time.Time) (int64, error)
	UnavailableStreaks(ctx context.Context, project string, since time.Time) ([]UnavailableStreak, error)
	DriftSums(ctx context.Context, project string, since time.Time) ([]UsageSum, error) // by vendor, model and model version
}

// SourceReader fetches one source and translates it into a batch. It writes nothing.
type SourceReader interface {
	Name() string
	Fetch(ctx context.Context, prev SourceState) (SourceBatch, error)
}

// SourceParser translates a public catalog file; the embedded seed reuses it.
type SourceParser interface {
	Parse(data []byte) (SourceBatch, error)
}

// Lister lists the models one vendor serves, with that vendor's key.
type Lister interface {
	List(ctx context.Context, t Target) ([]ListedModel, error)
}

// Estimator answers the expected monthly change of moving calls from one model to another.
type Estimator interface {
	Estimate(ctx context.Context, q EstimateQuery) (Estimate, error)
}

// MoveEvaluator compares the old and the new model of a move on an operation's test set. The evals workstream
// implements it; it reports and never blocks a move.
type MoveEvaluator interface {
	HasTestSet(ctx context.Context, project, operation string) (bool, error) // a suite with default: true
	Compare(ctx context.Context, req CompareRequest) (CompareResult, error)  // starts the run; Done is false
	Result(ctx context.Context, project, id string) (CompareResult, error)
}

// Prober sends one probe call through the gateway pipeline, in process.
type Prober interface {
	Probe(ctx context.Context, project, model, vendor string) (CallRow, error)
}
