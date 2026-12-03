package states

import "go.laravel.com/model"

// Scope is a query scope: pass it to a model query's Scope or WhereGroup to
// add its condition with AND, or to OrWhereGroup to add it with OR. Scope
// wraps a scope's conditions in parentheses joined with AND, so an OR inside
// a scope can't widen the query; that is why there is no OrWhereState.
type Scope[M any] = func(q *model.Builder[M]) *model.Builder[M]

// WhereState returns a scope that keeps models in one of states, like the
// Laravel package's whereState:
//
//	payments, err := model.Query[models.Payment]().
//		Scope(models.PaymentStates.WhereState(models.Pending, models.Paid)).
//		Get(r)
//
// For the Laravel package's orWhereState, use OrWhereGroup:
//
//	query.Scope(models.PaymentStates.WhereState(models.Paid)).
//		OrWhereGroup(models.PaymentStates.WhereState(models.Failed))
func (m *Machine[M, S]) WhereState(states ...S) Scope[M] {
	return func(q *model.Builder[M]) *model.Builder[M] {
		return q.WhereIn(m.column, names(states))
	}
}

// WhereNotState returns a scope that keeps models in none of states.
func (m *Machine[M, S]) WhereNotState(states ...S) Scope[M] {
	return func(q *model.Builder[M]) *model.Builder[M] {
		return q.WhereNotIn(m.column, names(states))
	}
}

// names returns states as plain strings for a query's bindings.
func names[S ~string](states []S) []string {
	out := make([]string, len(states))
	for i, state := range states {
		out[i] = string(state)
	}

	return out
}
