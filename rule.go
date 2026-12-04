package states

import (
	"context"

	"go.laravel.com/validation"
)

// Rule is the validation rule that [Machine.Rule] returns.
type Rule[M any, S ~string] struct {
	machine  *Machine[M, S]
	nullable bool
}

// Rule returns a validation rule that passes a registered state of the
// column, like the Laravel package's ValidStateRule:
//
//	rule.Field(&f.State, models.PaymentStates.Rule())
//
// The form field may be a string or the state type. A field the request
// leaves out passes; add rule.Required to need it. A null or empty value
// fails, and [Rule.Nullable] lets null through.
func (m *Machine[M, S]) Rule() Rule[M, S] {
	return Rule[M, S]{machine: m}
}

// Nullable returns a copy of the rule that also passes null, like the
// Laravel package's nullable(). An empty string still fails: it isn't a
// state, and the column would be left without one.
func (r Rule[M, S]) Nullable() Rule[M, S] {
	r.nullable = true

	return r
}

// Implicit makes the rule check a null or empty value too.
func (r Rule[M, S]) Implicit() bool {
	return true
}

// Validate fails a value that isn't a registered state.
func (r Rule[M, S]) Validate(ctx context.Context, field validation.Field) error {
	if !field.Present {
		return nil
	}
	if field.Empty() {
		if r.nullable && field.Value == nil {
			return nil
		}

		return field.Fail("The selected :attribute is invalid.")
	}
	if !r.machine.Has(S(field.String())) {
		return field.Fail("The selected :attribute is invalid.")
	}

	return nil
}

var _ validation.Rule = Rule[struct{}, string]{}
