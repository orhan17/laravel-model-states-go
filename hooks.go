package states

import (
	"context"

	"go.laravel.com/db"
)

// Creating gives a new model the default state when its state is empty, and
// refuses a state that isn't registered, an empty one included when the
// machine has no default. Call it from the model's Creating
// hook, which model.Create runs before the insert:
//
//	func (p *Payment) Creating(ctx context.Context) error {
//		return PaymentStates.Creating(ctx, p)
//	}
func (m *Machine[M, S]) Creating(ctx context.Context, model *M) error {
	state := m.field(model)
	if *state == "" {
		*state = m.initial
	}

	return m.known(*state)
}

// Updating refuses a write of a state that isn't registered, an empty one
// included, by model.Update or model.Save. Writes that leave the column out,
// or set it to nil or a db.Raw expression, pass. Call it from the model's Updating hook:
//
//	func (p *Payment) Updating(ctx context.Context, values db.Values) error {
//		return PaymentStates.Updating(ctx, p, values)
//	}
//
// Like the Laravel package, it doesn't make writes go through transitions:
// a direct write of another registered state is allowed.
func (m *Machine[M, S]) Updating(ctx context.Context, model *M, values db.Values) error {
	state, ok := stateOf[S](values[m.column])
	if !ok {
		return nil
	}

	return m.known(state)
}

// known returns [*UnknownStateError] when state isn't registered.
func (m *Machine[M, S]) known(state S) error {
	if !m.Has(state) {
		return &UnknownStateError{Model: modelName[M](), Column: m.column, State: string(state)}
	}

	return nil
}

// stateOf returns the state that a value written to the column holds, and
// false for a value that isn't a state, such as nil or a db.Raw expression.
func stateOf[S ~string](value any) (S, bool) {
	switch value := value.(type) {
	case S:
		return value, true
	case string:
		return S(value), true
	case *S:
		if value != nil {
			return *value, true
		}
	case *string:
		if value != nil {
			return S(*value), true
		}
	}

	return "", false
}
