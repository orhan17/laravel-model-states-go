package states

import (
	"context"
	"errors"
	"maps"
	"reflect"

	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/model"
)

// Transition is the logic of a transition between two states. Handle runs
// inside the transition's database transaction, with ctx carrying it, and
// returns the columns to write along with the new state, such as an error
// message for a failed payment:
//
//	type PendingToFailed struct {
//		Message string
//	}
//
//	func (t PendingToFailed) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
//		return db.Values{"failed_at": date.Now(ctx), "error_message": t.Message}, nil
//	}
//
// Handle must not change model's fields: the machine writes the returned
// columns and the new state, then reloads them onto model. It may write
// other rows with ctx, which roll back with the transition when it fails.
// The machine checks this by comparing model's fields before and after
// Handle, which is shallow: a change inside a map, a slice or a pointed-to
// value isn't caught, and isn't undone when the transition fails.
type Transition[M any, S ~string] interface {
	Handle(ctx context.Context, model *M, from, to S) (db.Values, error)
}

// Guard is implemented by transitions that may refuse to run, like the
// canTransition method of the Laravel package's transition classes. When
// CanTransition returns false, the transition fails with
// [*TransitionNotAllowedError], and [Machine.CanTransitionTo] and
// [Machine.TransitionableStates] leave the state out.
type Guard[M any, S ~string] interface {
	CanTransition(ctx context.Context, model *M, from, to S) bool
}

// DefaultTransition is the transition of an allowed pair without its own: it
// writes the new state and nothing else. Embed it in a struct to carry data
// to [StateChanged] listeners, and pass that struct to
// [Machine.TransitionWith] or [Machine.DefaultTransition].
type DefaultTransition[M any, S ~string] struct{}

// Handle writes no column besides the new state.
func (DefaultTransition[M, S]) Handle(ctx context.Context, model *M, from, to S) (db.Values, error) {
	return nil, nil
}

// StateChanged is the event a transition dispatches once it has written the
// new state. Inside a database transaction, its listeners run after the
// transaction commits, unless they were registered with
// laravel.ListenAtDispatch.
type StateChanged[M any, S ~string] struct {
	// Model is the model with its new state.
	Model M
	// Column is the state column.
	Column string
	// From is the state before the transition.
	From S
	// To is the new state.
	To S
	// Transition is the transition that ran.
	Transition Transition[M, S]
}

// ErrModelChanged is returned when a transition's Handle changed the model
// instead of returning the columns to write.
var ErrModelChanged = errors.New("states: a transition changed the model; return the columns to write from Handle instead")

// TransitionTo moves model to the state to with the transition allowed for
// that pair, in a database transaction:
//
//	err := models.PaymentStates.TransitionTo(r, &payment, models.Paid)
//
// TransitionTo locks the model's row, checks that its stored state is
// still model's state, runs the transition, writes the new state and the
// transition's columns with model.Update, and dispatches [StateChanged].
// It returns [*UnknownStateError] when to isn't registered,
// [*TransitionNotFoundError] when the transition isn't allowed,
// [*TransitionNotAllowedError] when a [Guard] refuses it, and
// [*StaleStateError] when another request changed the state first. When it
// fails, model is left as it was.
func (m *Machine[M, S]) TransitionTo(ctx context.Context, model *M, to S) error {
	return m.TransitionWith(ctx, model, to, nil)
}

// TransitionWith moves model to the state to like [Machine.TransitionTo],
// but runs t, filled in with data that only the caller knows, the way the
// Laravel package passes extra arguments of transitionTo to the
// transition's constructor:
//
//	err := models.PaymentStates.TransitionWith(r, &payment, models.Failed, models.PendingToFailed{Message: "Card declined"})
//
// The transition from model's state to to must still be allowed, and t must
// be of the type of the pair's transition, so its guard and logic always
// run: another type returns [*TransitionMismatchError]. Only pairs that run
// the built-in [DefaultTransition] take a transition of any type, such as a
// struct that embeds DefaultTransition to carry data to listeners. A nil t
// runs the pair's transition.
func (m *Machine[M, S]) TransitionWith(ctx context.Context, model *M, to S, t Transition[M, S]) error {
	from := m.State(model)
	t, err := m.resolve(from, to, t)
	if err != nil {
		return err
	}

	before := *model
	err = db.Transaction(ctx, func(ctx context.Context) error {
		return m.run(ctx, model, from, to, t)
	})
	if err != nil {
		*model = before
	}

	return err
}

// run performs the transition inside its database transaction.
func (m *Machine[M, S]) run(ctx context.Context, target *M, from, to S, t Transition[M, S]) error {
	stored, err := model.Query[M]().LockForUpdate().Find(ctx, model.Keys([]M{*target})[0])
	if err != nil {
		return err
	}
	if state := m.State(&stored); state != from {
		return &StaleStateError{Model: modelName[M](), Column: m.column, Expected: string(from), Stored: string(state)}
	}
	if guard, ok := t.(Guard[M, S]); ok && !guard.CanTransition(ctx, target, from, to) {
		return &TransitionNotAllowedError{Model: modelName[M](), Column: m.column, From: string(from), To: string(to)}
	}

	before := *target
	values, err := t.Handle(ctx, target, from, to)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before, *target) {
		return ErrModelChanged
	}

	values = maps.Clone(values)
	if values == nil {
		values = db.Values{}
	}
	values[m.column] = to
	if err := model.Update(ctx, target, values); err != nil {
		return err
	}

	e := StateChanged[M, S]{Model: *target, Column: m.column, From: from, To: to, Transition: t}
	var changed any = e
	if m.changed != nil {
		changed = m.changed(e)
	}
	if changed == nil {
		return nil
	}

	return event.Dispatch(ctx, changed)
}

// resolve returns the transition that runs from one state to another: t, or
// the pair's own when t is nil. It returns the error that stops the
// transition before it runs.
func (m *Machine[M, S]) resolve(from, to S, t Transition[M, S]) (Transition[M, S], error) {
	if err := m.check(from, to); err != nil {
		return nil, err
	}

	own := m.transition(from, to)
	if t == nil {
		return own, nil
	}
	if _, builtin := own.(DefaultTransition[M, S]); !builtin && reflect.TypeOf(t) != reflect.TypeOf(own) {
		return nil, &TransitionMismatchError{
			Model: modelName[M](), Column: m.column, From: string(from), To: string(to),
			Want: reflect.TypeOf(own).String(), Got: reflect.TypeOf(t).String(),
		}
	}

	return t, nil
}

// check returns the error that stops a transition from one state to another
// before it runs, or nil.
func (m *Machine[M, S]) check(from, to S) error {
	if !m.Has(to) {
		return &UnknownStateError{Model: modelName[M](), Column: m.column, State: string(to)}
	}
	if !m.Allows(from, to) {
		return &TransitionNotFoundError{Model: modelName[M](), Column: m.column, From: string(from), To: string(to)}
	}

	return nil
}

// CanTransitionTo reports whether model may move to the state to: the state
// is registered, the transition is allowed, and its [Guard], if it has one,
// lets it run.
func (m *Machine[M, S]) CanTransitionTo(ctx context.Context, model *M, to S) bool {
	return m.CanTransitionWith(ctx, model, to, nil)
}

// CanTransitionWith reports whether model may move to the state to with t, as
// [Machine.TransitionWith] would run it. A nil t checks the pair's transition.
func (m *Machine[M, S]) CanTransitionWith(ctx context.Context, model *M, to S, t Transition[M, S]) bool {
	from := m.State(model)
	t, err := m.resolve(from, to, t)
	if err != nil {
		return false
	}
	if guard, ok := t.(Guard[M, S]); ok {
		return guard.CanTransition(ctx, model, from, to)
	}

	return true
}

// TransitionableStates returns the states that model may move to, in the
// order they were registered. A state that model may only stay in because of
// [Machine.IgnoreSameState] isn't listed. Count them with len.
func (m *Machine[M, S]) TransitionableStates(ctx context.Context, model *M) []S {
	from := m.State(model)
	states := []S{}
	for _, to := range m.states {
		if m.listed(from, to) && m.CanTransitionTo(ctx, model, to) {
			states = append(states, to)
		}
	}

	return states
}
