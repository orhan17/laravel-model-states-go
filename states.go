// Package states is a port of spatie/laravel-model-states to Laravel Go:
// state machines for model columns. A state is a constant of a named string
// type stored in a text column, and a [Machine] says which state a new model
// starts in and which transitions between states are allowed, with custom
// logic and checks for the transitions that need them.
package states

import (
	"fmt"
	"reflect"
	"slices"
)

// Machine describes the states of one model column: the states it may hold,
// the default for new models, and the transitions allowed between states.
// M is the model and S the named string type of the column's states.
//
// Build a machine once, in a package-level variable next to the model, and
// don't change it once the application uses it:
//
//	var PaymentStates = states.New("state", func(p *Payment) *PaymentState { return &p.State }).
//		Default(Pending).
//		Allow(Pending, Paid).
//		Allow(Paid, Refunded).
//		AllowUsing(Pending, Failed, PendingToFailed{})
type Machine[M any, S ~string] struct {
	column     string
	field      func(m *M) *S
	states     []S
	initial    S
	allowed    map[pair[S]]Transition[M, S]
	allowAll   bool
	ignoreSame bool
	fallback   Transition[M, S]
	changed    func(e StateChanged[M, S]) any
}

// pair is a transition between two states.
type pair[S ~string] struct {
	from, to S
}

// New returns a machine for the column that field points to on a model.
// It panics if column is empty or field is nil.
func New[M any, S ~string](column string, field func(m *M) *S) *Machine[M, S] {
	if column == "" {
		panic("states: New needs the name of the state column")
	}
	if field == nil {
		panic("states: New needs a function that returns the state field of a model")
	}

	return &Machine[M, S]{column: column, field: field, allowed: map[pair[S]]Transition[M, S]{}}
}

// Register adds states that the column may hold. States named by
// [Machine.Default], [Machine.Allow], and [Machine.AllowUsing] are registered
// already, so only states without a transition need it, or every state for
// [Machine.AllowAll]. It panics on an empty state, which stands for no state.
func (m *Machine[M, S]) Register(states ...S) *Machine[M, S] {
	for _, state := range states {
		m.register(state)
	}

	return m
}

// Default makes state the state of a new model whose state is empty, when
// [Machine.Creating] runs in its Creating hook.
func (m *Machine[M, S]) Default(state S) *Machine[M, S] {
	m.register(state)
	m.initial = state

	return m
}

// Allow allows the transition from one state to another with the default
// transition, which writes the new state and nothing else.
func (m *Machine[M, S]) Allow(from, to S) *Machine[M, S] {
	m.register(from)
	m.register(to)
	m.allowed[pair[S]{from, to}] = nil

	return m
}

// AllowUsing allows the transition from one state to another with t, a
// transition that does more than write the new state. It panics if t is nil.
func (m *Machine[M, S]) AllowUsing(from, to S, t Transition[M, S]) *Machine[M, S] {
	if t == nil {
		panic(fmt.Sprintf("states: AllowUsing(%q, %q) needs a transition", from, to))
	}
	m.Allow(from, to)
	m.allowed[pair[S]{from, to}] = t

	return m
}

// AllowAll allows a transition between any two registered states, from a
// state to itself included, like the Laravel package's allowAllTransitions.
// States registered after the call are included too.
func (m *Machine[M, S]) AllowAll() *Machine[M, S] {
	m.allowAll = true

	return m
}

// IgnoreSameState allows a transition from every state to itself. It writes
// nothing, but still dispatches [StateChanged].
func (m *Machine[M, S]) IgnoreSameState() *Machine[M, S] {
	m.ignoreSame = true

	return m
}

// DefaultTransition replaces the transition of every allowed pair that has
// none of its own, like the Laravel package's default_transition setting.
// It panics if t is nil.
func (m *Machine[M, S]) DefaultTransition(t Transition[M, S]) *Machine[M, S] {
	if t == nil {
		panic("states: DefaultTransition needs a transition")
	}
	m.fallback = t

	return m
}

// ChangedEvent makes transitions dispatch the event that event returns in
// place of [StateChanged], such as an application's own event type.
// It panics if event is nil.
func (m *Machine[M, S]) ChangedEvent(event func(e StateChanged[M, S]) any) *Machine[M, S] {
	if event == nil {
		panic("states: ChangedEvent needs a function")
	}
	m.changed = event

	return m
}

func (m *Machine[M, S]) register(state S) {
	if state == "" {
		panic(fmt.Sprintf("states: the %s column of %s can't have an empty state", m.column, modelName[M]()))
	}
	if !slices.Contains(m.states, state) {
		m.states = append(m.states, state)
	}
}

// Column returns the name of the state column.
func (m *Machine[M, S]) Column() string {
	return m.column
}

// States returns the registered states in the order they were first named.
func (m *Machine[M, S]) States() []S {
	return slices.Clone(m.states)
}

// DefaultState returns the state of new models, and false when there is none.
func (m *Machine[M, S]) DefaultState() (S, bool) {
	return m.initial, m.initial != ""
}

// Has reports whether state is one of the registered states.
func (m *Machine[M, S]) Has(state S) bool {
	return slices.Contains(m.states, state)
}

// State returns model's current state.
func (m *Machine[M, S]) State(model *M) S {
	return *m.field(model)
}

// Allows reports whether the transition from one state to another is
// allowed, before any check of its own that the transition makes.
func (m *Machine[M, S]) Allows(from, to S) bool {
	if m.ignoreSame && from == to {
		return true
	}

	return m.listed(from, to)
}

// listed reports whether the configuration lists the transition, either
// itself or with AllowAll.
func (m *Machine[M, S]) listed(from, to S) bool {
	if _, ok := m.allowed[pair[S]{from, to}]; ok {
		return true
	}

	return m.allowAll && m.Has(from) && m.Has(to)
}

// transition returns the transition that runs from one state to another.
func (m *Machine[M, S]) transition(from, to S) Transition[M, S] {
	if t := m.allowed[pair[S]{from, to}]; t != nil {
		return t
	}
	if m.fallback != nil {
		return m.fallback
	}

	return DefaultTransition[M, S]{}
}

func modelName[M any]() string {
	return reflect.TypeFor[M]().Name()
}
