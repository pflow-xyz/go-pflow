// Package tokenmodel defines abstract building blocks for formal models.
// It provides a generalization that subsumes Petri nets and other formalisms.
// ERC token standards are compositions of tokenmodel primitives.
package tokenmodel

// Kind discriminates between token-counting and data-holding states.
type Kind string

const (
	// TokenState holds an integer count (classic Petri net "tokens-as-money").
	// Firing semantics: input arcs decrement count, output arcs increment count.
	// Used for control flow, synchronization, enablement conditions.
	TokenState Kind = "token"

	// DataState holds typed structured data ("tokens-as-data").
	// Firing semantics: arcs specify keys for map access and transformation.
	// Used for ERC state: balances, owners, allowances, approvals.
	DataState Kind = "data"
)

// State represents a named container in a schema.
// The Kind field determines whether this is a countable token state
// or a structured data state.
type State struct {
	ID   string `json:"id"`
	Kind Kind   `json:"kind,omitempty"` // "token" or "data" (default: "data")

	// For TokenState: Initial is an int (token count)
	// For DataState: Initial can be any value (map, struct, etc.)
	Initial any `json:"initial,omitempty"`

	// Type describes the state's type schema.
	// For TokenState: typically empty or "int"
	// For DataState: e.g., "map[address]uint256", "map[tokenId]address"
	Type string `json:"type,omitempty"`

	// Exported states are bound across schemas via external bindings.
	Exported bool `json:"exported,omitempty"`

	// Capacity bounds a token state: no firing may leave it holding more.
	// Zero is unbounded. Wire-compatible with pflow-rs's State.capacity.
	Capacity int64 `json:"capacity,omitempty"`
}

// IsToken returns true if this is a token-counting state.
func (s *State) IsToken() bool {
	return s.Kind == TokenState
}

// IsData returns true if this is a data-holding state.
func (s *State) IsData() bool {
	return s.Kind == DataState || s.Kind == "" // default to data
}

// InitialTokens returns the initial token count (for TokenState).
// Returns 0 if not a token state or if Initial is not numeric.
func (s *State) InitialTokens() int {
	if !s.IsToken() {
		return 0
	}
	switch v := s.Initial.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	default:
		return 0
	}
}

// Action represents a state-changing operation.
// Generalizes Petri net "Transition" to support arbitrary transformations.
type Action struct {
	ID    string `json:"id"`
	Guard string `json:"guard,omitempty"` // precondition expression

	// EventID links this action to an Event for sync.
	// When this event is emitted on-chain, this action's arcs are applied.
	EventID string `json:"event_id,omitempty"`

	// EventBindings maps event parameter names to action variable names.
	// e.g., {"from": "sender"} if event uses "from" but action uses "sender".
	// If empty, event parameter names are used directly.
	EventBindings map[string]string `json:"event_bindings,omitempty"`

	// Access is who may fire the action, as an OpenZeppelin modifier:
	// "onlyOwner" (the caller is the owner place) or "onlyRole(R)"
	// (hasRole(R, caller)). Empty: anyone. See pflow-rs docs/standards.md.
	Access string `json:"access,omitempty"`

	// Bindings are values the transaction carries from outside the net
	// (the clock, a view, a signature check, a callback's answer), read by
	// the guard by name.
	Bindings []Binding `json:"bindings,omitempty"`

	// Errors maps a guard clause (the 1-based top-level && conjunct, as
	// written) to the custom error the standard mandates for it
	// (OpenZeppelin's ERC20InsufficientBalance): a refused firing names the
	// error of the first clause that does not hold. See pflow-rs
	// docs/standards.md.
	Errors []ClauseError `json:"errors,omitempty"`

	// Emits are events emitted after EventID, each when its condition
	// holds (EIP-5192's Locked on a mint that locks).
	Emits []Emit `json:"emits,omitempty"`
}

// ClauseError is a guard clause's custom error: the declared error and its
// arguments, guard expressions over the input marking and the bindings.
type ClauseError struct {
	Clause int      `json:"clause"`
	Error  string   `json:"error"`
	Args   []string `json:"args,omitempty"`
}

// Emit is an event emission: the event, an expression per parameter, and
// an optional condition (empty: always).
type Emit struct {
	Event    string            `json:"event"`
	Bindings map[string]string `json:"bindings,omitempty"`
	When     string            `json:"when,omitempty"`
}

// View is a declared read-only function: a constant from a genesis
// parameter ("$name"), or OpenZeppelin's tokenURI rule
// "concat($baseURI, tokenId)"; Require must hold, else it reverts with
// Error.
type View struct {
	Name    string       `json:"name"`
	Params  []Param      `json:"params,omitempty"`
	Returns string       `json:"returns"`
	Value   string       `json:"value"`
	Require string       `json:"require,omitempty"`
	Error   *ClauseError `json:"error,omitempty"`
}

// Interface is an ERC-165 interface supportsInterface reports.
type Interface struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// Binding is a typed value a transaction supplies from outside the net.
// Source is "clock", "view", "signature", "callback" or "verifier"; Call
// says what the value is, in the standard's own terms.
type Binding struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Source string `json:"source"`
	Call   string `json:"call,omitempty"`
}

// Role is an access-control role: its name for guards, its bytes32 id
// ("0x" and 64 hex digits) and the name of the role that administers it
// (empty: DEFAULT_ADMIN_ROLE).
type Role struct {
	Name  string `json:"name"`
	ID    string `json:"id"`
	Admin string `json:"admin,omitempty"`
}

// StructType is a struct value type a state may hold; its zero value has
// every field at its type's zero.
type StructType struct {
	Name   string  `json:"name"`
	Fields []Field `json:"fields"`
}

// Field is one field of a StructType.
type Field struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Param is a deployment parameter a state's initial value names as "$name".
type Param struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// ErrorDecl is a custom error a backend reverts with.
type ErrorDecl struct {
	ID         string           `json:"id"`
	Signature  string           `json:"signature"`
	Parameters []EventParameter `json:"parameters"`
}

// Arc connects states and actions, defining state transformation flow.
// Semantics depend on the connected state's Kind:
//   - TokenState: Weight tokens (default 1) are consumed on input and produced
//     on output; Type selects normal, inhibitor or read semantics
//   - DataState: Keys specify map access path, Value specifies the binding name
type Arc struct {
	Source string   `json:"source"`           // state or action ID
	Target string   `json:"target"`           // state or action ID
	Keys   []string `json:"keys,omitempty"`   // for DataState: binding names for map keys
	Value  string   `json:"value,omitempty"`  // for DataState: binding name for value (default: "amount")
	Weight int      `json:"weight,omitempty"` // for TokenState: tokens moved/tested (0 = 1)
	Type   ArcType  `json:"type,omitempty"`   // for TokenState: normal (""), "inhibitor" or "read"
	// Batch: the arc applies once per element of its array bindings
	// (ids, values), scalar bindings repeated.
	Batch bool `json:"batch,omitempty"`
}

// ArcType discriminates normal, inhibitor and read arcs. Wire-compatible with
// pflow-rs's tokenmodel ArcType and metamodel.ArcType.
type ArcType string

const (
	NormalArc    ArcType = ""
	InhibitorArc ArcType = "inhibitor"
	ReadArc      ArcType = "read"
)

// EffectiveWeight returns Weight, defaulting an unset (or non-positive) weight to 1.
func (a Arc) EffectiveWeight() int {
	if a.Weight <= 0 {
		return 1
	}
	return a.Weight
}

// IsReadOnly reports whether the arc only tests the marking and moves no tokens.
func (a Arc) IsReadOnly() bool { return a.Type == InhibitorArc || a.Type == ReadArc }

// Constraint represents a property that must hold across all snapshots.
// Constraints are checked after each action executes (unless disabled).
type Constraint struct {
	ID   string `json:"id"`
	Expr string `json:"expr"` // expression over snapshot (e.g., "sum(balances) == totalSupply")
}

// Event defines an Ethereum event that can trigger state changes.
// Events bridge on-chain logs to off-chain state reconstruction.
type Event struct {
	// ID is the unique identifier (e.g., "Transfer", "Mint")
	ID string `json:"id"`

	// Signature is the Solidity event signature
	// e.g., "Transfer(uint256,uint256,address,address,uint256)"
	Signature string `json:"signature"`

	// Topic is the keccak256 hash of the signature (optional, can be computed)
	// e.g., "0x2241a25efee990cbf41182c5b8b2a9e8ff1fcf955ae348d3978a44e371396c36"
	Topic string `json:"topic,omitempty"`

	// Parameters define the event's data layout
	Parameters []EventParameter `json:"parameters"`
}

// EventParameter defines a single parameter in an event signature.
type EventParameter struct {
	// Name of the parameter (e.g., "from", "to", "amount")
	Name string `json:"name"`

	// Type is the Solidity type (e.g., "address", "uint256", "bool")
	Type string `json:"type"`

	// Indexed indicates if this parameter is in topics (vs data)
	Indexed bool `json:"indexed,omitempty"`
}

// Schema is a complete tokenmodel definition.
// It defines the structure and behavior of a formal model.
type Schema struct {
	Name        string       `json:"name,omitempty"`
	Version     string       `json:"version,omitempty"`
	States      []State      `json:"states"`
	Actions     []Action     `json:"actions"`
	Arcs        []Arc        `json:"arcs"`
	Constraints []Constraint `json:"constraints,omitempty"`
	Events      []Event      `json:"events,omitempty"` // Ethereum events for sync

	Errors  []ErrorDecl  `json:"errors,omitempty"`  // custom errors
	Types   []StructType `json:"types,omitempty"`   // struct value types
	Roles   []Role       `json:"roles,omitempty"`   // access-control roles
	Genesis []Param      `json:"genesis,omitempty"` // deployment parameters

	GenesisEvents []Emit      `json:"genesis_events,omitempty"` // events the deployment emits
	Views         []View      `json:"views,omitempty"`          // declared read-only functions
	Interfaces    []Interface `json:"interfaces,omitempty"`     // ERC-165 interfaces
}

// StructType returns the declared struct type with this name, or nil.
func (s *Schema) StructType(name string) *StructType {
	for i := range s.Types {
		if s.Types[i].Name == name {
			return &s.Types[i]
		}
	}
	return nil
}

// RoleByName returns the declared role with this name, or nil.
func (s *Schema) RoleByName(name string) *Role {
	for i := range s.Roles {
		if s.Roles[i].Name == name {
			return &s.Roles[i]
		}
	}
	return nil
}

// NewSchema creates a new empty schema.
func NewSchema(name string) *Schema {
	return &Schema{
		Name:        name,
		Version:     "1.0.0",
		States:      make([]State, 0),
		Actions:     make([]Action, 0),
		Arcs:        make([]Arc, 0),
		Constraints: make([]Constraint, 0),
		Events:      make([]Event, 0),
	}
}

// AddState adds a state to the schema.
func (s *Schema) AddState(st State) *Schema {
	s.States = append(s.States, st)
	return s
}

// AddTokenState adds a token-counting state to the schema.
func (s *Schema) AddTokenState(id string, initial int) *Schema {
	return s.AddState(State{
		ID:      id,
		Kind:    TokenState,
		Initial: initial,
		Type:    "int",
	})
}

// AddDataState adds a data-holding state to the schema.
func (s *Schema) AddDataState(id string, typ string, initial any, exported bool) *Schema {
	return s.AddState(State{
		ID:       id,
		Kind:     DataState,
		Type:     typ,
		Initial:  initial,
		Exported: exported,
	})
}

// AddAction adds an action to the schema.
func (s *Schema) AddAction(a Action) *Schema {
	s.Actions = append(s.Actions, a)
	return s
}

// AddArc adds an arc to the schema.
func (s *Schema) AddArc(a Arc) *Schema {
	s.Arcs = append(s.Arcs, a)
	return s
}

// AddConstraint adds a constraint to the schema.
func (s *Schema) AddConstraint(c Constraint) *Schema {
	s.Constraints = append(s.Constraints, c)
	return s
}

// StateByID returns a state by its ID, or nil if not found.
func (s *Schema) StateByID(id string) *State {
	for i := range s.States {
		if s.States[i].ID == id {
			return &s.States[i]
		}
	}
	return nil
}

// StateIsExported returns true if the state is exported (bound across schemas).
func (s *Schema) StateIsExported(id string) bool {
	if st := s.StateByID(id); st != nil {
		return st.Exported
	}
	return false
}

// TokenStates returns all token-counting states.
func (s *Schema) TokenStates() []State {
	var result []State
	for _, st := range s.States {
		if st.IsToken() {
			result = append(result, st)
		}
	}
	return result
}

// DataStates returns all data-holding states.
func (s *Schema) DataStates() []State {
	var result []State
	for _, st := range s.States {
		if st.IsData() {
			result = append(result, st)
		}
	}
	return result
}

// ActionByID returns an action by its ID, or nil if not found.
func (s *Schema) ActionByID(id string) *Action {
	for i := range s.Actions {
		if s.Actions[i].ID == id {
			return &s.Actions[i]
		}
	}
	return nil
}

// InputArcs returns all arcs flowing into an action.
func (s *Schema) InputArcs(actionID string) []Arc {
	var result []Arc
	for _, arc := range s.Arcs {
		if arc.Target == actionID {
			result = append(result, arc)
		}
	}
	return result
}

// OutputArcs returns all arcs flowing out of an action.
func (s *Schema) OutputArcs(actionID string) []Arc {
	var result []Arc
	for _, arc := range s.Arcs {
		if arc.Source == actionID {
			result = append(result, arc)
		}
	}
	return result
}

// AddEvent adds an event to the schema.
func (s *Schema) AddEvent(e Event) *Schema {
	s.Events = append(s.Events, e)
	return s
}

// EventByID returns an event by its ID, or nil if not found.
func (s *Schema) EventByID(id string) *Event {
	for i := range s.Events {
		if s.Events[i].ID == id {
			return &s.Events[i]
		}
	}
	return nil
}

// ActionForEvent returns the action linked to an event, or nil if not found.
func (s *Schema) ActionForEvent(eventID string) *Action {
	for i := range s.Actions {
		if s.Actions[i].EventID == eventID {
			return &s.Actions[i]
		}
	}
	return nil
}
