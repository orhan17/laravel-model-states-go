package states_test

import (
	"slices"
	"testing"

	"go.laravel.com/model"

	states "github.com/orhan17/laravel-model-states-go"
)

func TestStateScopes(t *testing.T) {
	ctx := newApp(t).Context()
	for _, state := range []PaymentState{Pending, Paid, Failed, Refunded} {
		createPayment(t, ctx, 100, state)
	}

	for _, tt := range []struct {
		name   string
		scopes []states.Scope[Payment]
		or     states.Scope[Payment]
		want   []PaymentState
	}{
		{"WhereState", []states.Scope[Payment]{paymentStates.WhereState(Paid)}, nil, []PaymentState{Paid}},
		{"WhereState of several", []states.Scope[Payment]{paymentStates.WhereState(Pending, Paid)}, nil, []PaymentState{Pending, Paid}},
		{"WhereState of none", []states.Scope[Payment]{paymentStates.WhereState()}, nil, []PaymentState{}},
		{"WhereNotState", []states.Scope[Payment]{paymentStates.WhereNotState(Pending)}, nil, []PaymentState{Paid, Failed, Refunded}},
		{"WhereNotState of several", []states.Scope[Payment]{paymentStates.WhereNotState(Failed, Refunded)}, nil, []PaymentState{Pending, Paid}},
		{"WhereState or WhereState", []states.Scope[Payment]{paymentStates.WhereState(Paid)}, paymentStates.WhereState(Failed), []PaymentState{Paid, Failed}},
		{"WhereState or WhereNotState", []states.Scope[Payment]{paymentStates.WhereState(Paid)}, paymentStates.WhereNotState(Pending, Paid, Failed), []PaymentState{Paid, Refunded}},
		{"WhereNotState and WhereNotState", []states.Scope[Payment]{paymentStates.WhereNotState(Pending), paymentStates.WhereNotState(Refunded)}, nil, []PaymentState{Paid, Failed}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			query := model.Query[Payment]().OrderBy("id")
			for _, scope := range tt.scopes {
				query = query.Scope(scope)
			}
			if tt.or != nil {
				query = query.OrWhereGroup(tt.or)
			}
			payments, err := query.Get(ctx)
			if err != nil {
				t.Fatal(err)
			}

			got := []PaymentState{}
			for _, payment := range payments {
				got = append(got, payment.State)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("states = %v, want %v", got, tt.want)
			}
		})
	}
}
