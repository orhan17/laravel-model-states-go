package states_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	states "github.com/orhan17/laravel-model-states-go"
)

func TestTransitionToWritesTheNewState(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	if err := paymentStates.TransitionTo(ctx, &payment, Paid); err != nil {
		t.Fatal(err)
	}

	if payment.State != Paid {
		t.Fatalf("state = %q, want %q", payment.State, Paid)
	}
	if state := stored(t, ctx, payment); state != Paid {
		t.Fatalf("stored state = %q, want %q", state, Paid)
	}
	if payment.ErrorMessage != nil {
		t.Fatalf("the default transition wrote an error message: %q", *payment.ErrorMessage)
	}
}

func TestTransitionToRefusesATransitionThatIsNotAllowed(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Paid)

	err := paymentStates.TransitionTo(ctx, &payment, Pending)

	var notFound *states.TransitionNotFoundError
	if !errors.As(err, &notFound) || notFound.From != "paid" || notFound.To != "pending" || notFound.Column != "state" || notFound.Model != "Payment" {
		t.Fatalf("TransitionTo() = %v, want a TransitionNotFoundError", err)
	}
	if payment.State != Paid || stored(t, ctx, payment) != Paid {
		t.Fatal("a refused transition changed the state")
	}
}

func TestTransitionToRefusesAnUnknownState(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	err := paymentStates.TransitionTo(ctx, &payment, "bogus")

	var unknown *states.UnknownStateError
	if !errors.As(err, &unknown) || unknown.State != "bogus" {
		t.Fatalf("TransitionTo() = %v, want an UnknownStateError", err)
	}
}

func TestCustomTransitionWritesItsColumns(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	if err := paymentStates.TransitionTo(ctx, &payment, Failed); err != nil {
		t.Fatal(err)
	}

	if payment.State != Failed || payment.ErrorMessage == nil || *payment.ErrorMessage != "Payment failed" {
		t.Fatalf("payment = %+v", payment)
	}
	fresh, err := model.Fresh(ctx, &payment)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.State != Failed || fresh.ErrorMessage == nil || *fresh.ErrorMessage != "Payment failed" {
		t.Fatalf("stored payment = %+v", fresh)
	}
}

func TestTransitionWithPassesTheCallersData(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	if err := paymentStates.TransitionWith(ctx, &payment, Failed, PendingToFailed{Message: "Card declined"}); err != nil {
		t.Fatal(err)
	}

	if payment.ErrorMessage == nil || *payment.ErrorMessage != "Card declined" {
		t.Fatalf("error message = %v", payment.ErrorMessage)
	}
}

func TestTransitionWithStillNeedsAnAllowedTransition(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Refunded)

	err := paymentStates.TransitionWith(ctx, &payment, Pending, Silent{})

	var notFound *states.TransitionNotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("TransitionWith() = %v, want a TransitionNotFoundError", err)
	}
}

func TestGuardRefusesTheTransition(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 0, Paid)

	err := paymentStates.TransitionTo(ctx, &payment, Refunded)

	var notAllowed *states.TransitionNotAllowedError
	if !errors.As(err, &notAllowed) || notAllowed.From != "paid" || notAllowed.To != "refunded" {
		t.Fatalf("TransitionTo() = %v, want a TransitionNotAllowedError", err)
	}
	if countRefunds(t, ctx) != 0 || stored(t, ctx, payment) != Paid {
		t.Fatal("a refused transition ran")
	}
}

func TestTransitionWritesOtherRowsInItsTransaction(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Paid)

	if err := paymentStates.TransitionTo(ctx, &payment, Refunded); err != nil {
		t.Fatal(err)
	}

	if countRefunds(t, ctx) != 1 || stored(t, ctx, payment) != Refunded {
		t.Fatal("the refund transition didn't write its rows")
	}
}

func TestAFailingTransitionRollsBack(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Paid)
	before := payment

	err := paymentStates.TransitionWith(ctx, &payment, Refunded, PaidToRefunded{Fail: true})

	if !errors.Is(err, errRefund) {
		t.Fatalf("TransitionWith() = %v, want %v", err, errRefund)
	}
	if countRefunds(t, ctx) != 0 {
		t.Fatal("the refund row of a failed transition stayed")
	}
	if stored(t, ctx, payment) != Paid || payment != before {
		t.Fatalf("a failed transition changed the payment to %+v", payment)
	}
}

func TestHandleMustNotChangeTheModel(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	err := paymentStates.TransitionWith(ctx, &payment, Paid, changesModel{})

	if !errors.Is(err, states.ErrModelChanged) {
		t.Fatalf("TransitionWith() = %v, want ErrModelChanged", err)
	}
	if payment.ErrorMessage != nil || payment.State != Pending || stored(t, ctx, payment) != Pending {
		t.Fatalf("the refused transition left the payment as %+v", payment)
	}
}

func TestAStaleStateIsRefused(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")
	other := payment

	if err := paymentStates.TransitionTo(ctx, &other, Paid); err != nil {
		t.Fatal(err)
	}
	err := paymentStates.TransitionTo(ctx, &payment, Failed)

	var stale *states.StaleStateError
	if !errors.As(err, &stale) || stale.Expected != "pending" || stale.Stored != "paid" {
		t.Fatalf("TransitionTo() = %v, want a StaleStateError", err)
	}
	if stored(t, ctx, payment) != Paid {
		t.Fatal("a stale transition wrote its state")
	}
}

func TestTransitionOfADeletedModelFails(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")
	if err := model.Delete(ctx, &payment); err != nil {
		t.Fatal(err)
	}

	if err := paymentStates.TransitionTo(ctx, &payment, Paid); !db.IsNotFound(err) {
		t.Fatalf("TransitionTo() = %v, want a not found error", err)
	}
}

func TestIgnoreSameStateLetsAModelStay(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")
	machine := states.New("state", paymentState).Allow(Pending, Paid).IgnoreSameState()

	if err := machine.TransitionTo(ctx, &payment, Pending); err != nil {
		t.Fatal(err)
	}
	if err := paymentStates.TransitionTo(ctx, &payment, Pending); err == nil {
		t.Fatal("a machine without IgnoreSameState let a model stay")
	}
}

func TestAllowAllTransitionsBetweenRegisteredStates(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Refunded)
	machine := states.New("state", paymentState).Register(Pending, Paid, Refunded).AllowAll()

	for _, to := range []PaymentState{Pending, Refunded, Paid, Paid} {
		if err := machine.TransitionTo(ctx, &payment, to); err != nil {
			t.Fatalf("TransitionTo(%q) = %v", to, err)
		}
	}
	if stored(t, ctx, payment) != Paid {
		t.Fatal("AllowAll didn't move the payment")
	}
}

func TestCanTransitionTo(t *testing.T) {
	ctx := newApp(t).Context()
	pending := createPayment(t, ctx, 100, "")
	paid := createPayment(t, ctx, 100, Paid)
	free := createPayment(t, ctx, 0, Paid)

	for _, tt := range []struct {
		payment Payment
		to      PaymentState
		want    bool
	}{
		{pending, Paid, true},
		{pending, Failed, true},
		{pending, Refunded, false},
		{pending, Pending, false},
		{pending, "bogus", false},
		{paid, Refunded, true},
		{free, Refunded, false},
	} {
		if got := paymentStates.CanTransitionTo(ctx, &tt.payment, tt.to); got != tt.want {
			t.Errorf("CanTransitionTo(%q -> %q, amount %d) = %v, want %v", tt.payment.State, tt.to, tt.payment.Amount, got, tt.want)
		}
	}

	if !paymentStates.CanTransitionWith(ctx, &pending, Paid, Silent{}) {
		t.Error("CanTransitionWith refuses a transition without a guard")
	}
	if paymentStates.CanTransitionWith(ctx, &free, Refunded, PaidToRefunded{}) {
		t.Error("CanTransitionWith skips the guard of the given transition")
	}
	if paymentStates.CanTransitionWith(ctx, &paid, Pending, Silent{}) {
		t.Error("CanTransitionWith allows a transition that isn't allowed")
	}
}

func TestTransitionableStates(t *testing.T) {
	ctx := newApp(t).Context()
	pending := createPayment(t, ctx, 100, "")
	paid := createPayment(t, ctx, 100, Paid)
	free := createPayment(t, ctx, 0, Paid)
	refunded := createPayment(t, ctx, 100, Refunded)

	for _, tt := range []struct {
		payment Payment
		want    []PaymentState
	}{
		{pending, []PaymentState{Paid, Failed}},
		{paid, []PaymentState{Refunded}},
		{free, []PaymentState{}},
		{refunded, []PaymentState{}},
	} {
		got := paymentStates.TransitionableStates(ctx, &tt.payment)
		if got == nil || !slices.Equal(got, tt.want) {
			t.Errorf("TransitionableStates(%q, amount %d) = %#v, want %v", tt.payment.State, tt.payment.Amount, got, tt.want)
		}
	}

	same := states.New("state", paymentState).Allow(Pending, Paid).IgnoreSameState()
	if got := same.TransitionableStates(ctx, &pending); !slices.Equal(got, []PaymentState{Paid}) {
		t.Errorf("TransitionableStates with IgnoreSameState = %v, want [paid]", got)
	}

	all := states.New("state", paymentState).Register(Pending, Paid).AllowAll()
	if got := all.TransitionableStates(ctx, &pending); !slices.Equal(got, []PaymentState{Pending, Paid}) {
		t.Errorf("TransitionableStates with AllowAll = %v, want [pending paid]", got)
	}
}

// sharedValues returns the same map on every run.
type sharedValues struct {
	values db.Values
}

func (t sharedValues) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	return t.values, nil
}

func TestTheTransitionsColumnsAreNotChanged(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")
	transition := sharedValues{values: db.Values{"error_message": "shared"}}

	// pending -> paid runs the built-in transition, so it takes any other.
	if err := paymentStates.TransitionWith(ctx, &payment, Paid, transition); err != nil {
		t.Fatal(err)
	}

	if len(transition.values) != 1 {
		t.Fatalf("the machine wrote into the transition's map: %v", transition.values)
	}
	if payment.ErrorMessage == nil || *payment.ErrorMessage != "shared" {
		t.Fatalf("error message = %v", payment.ErrorMessage)
	}
}
