package states_test

import (
	"context"
	"errors"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	states "github.com/orhan17/laravel-model-states-go"
)

func TestTransitionWithCantSkipThePairsOwnTransition(t *testing.T) {
	ctx := newApp(t).Context()
	free := createPayment(t, ctx, 0, Paid)

	for _, other := range []states.Transition[Payment, PaymentState]{
		Silent{},
		states.DefaultTransition[Payment, PaymentState]{},
		&PaidToRefunded{},
	} {
		err := paymentStates.TransitionWith(ctx, &free, Refunded, other)
		var mismatch *states.TransitionMismatchError
		if !errors.As(err, &mismatch) || mismatch.From != "paid" || mismatch.To != "refunded" {
			t.Errorf("TransitionWith(%T) = %v, want a TransitionMismatchError", other, err)
		}
		if paymentStates.CanTransitionWith(ctx, &free, Refunded, other) {
			t.Errorf("CanTransitionWith(%T) = true, want false", other)
		}
	}

	// The pair's own type still runs, with its guard.
	err := paymentStates.TransitionWith(ctx, &free, Refunded, PaidToRefunded{})
	var notAllowed *states.TransitionNotAllowedError
	if !errors.As(err, &notAllowed) {
		t.Errorf("TransitionWith(PaidToRefunded) = %v, want the guard's refusal", err)
	}
	if free.State != Paid || stored(t, ctx, free) != Paid || countRefunds(t, ctx) != 0 {
		t.Errorf("the payment moved: %q, %q, %d refunds", free.State, stored(t, ctx, free), countRefunds(t, ctx))
	}
}

func TestTheMismatchErrorNamesBothTransitions(t *testing.T) {
	err := &states.TransitionMismatchError{Model: "Payment", Column: "state", From: "paid", To: "refunded", Want: "PaidToRefunded", Got: "Silent"}
	if got, want := err.Error(), `states: Payment.state goes from "paid" to "refunded" with a PaidToRefunded, not a Silent`; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// audited is an application's own default transition.
type audited struct {
	Reason string
}

func (audited) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	return nil, nil
}

func TestTransitionWithCantSkipTheMachinesDefaultTransition(t *testing.T) {
	ctx := newApp(t).Context()
	machine := states.New("state", paymentState).Allow(Pending, Paid).DefaultTransition(audited{})
	payment := createPayment(t, ctx, 100, "")

	var mismatch *states.TransitionMismatchError
	if err := machine.TransitionWith(ctx, &payment, Paid, Silent{}); !errors.As(err, &mismatch) {
		t.Fatalf("TransitionWith(Silent) = %v, want a TransitionMismatchError", err)
	}
	if err := machine.TransitionWith(ctx, &payment, Paid, audited{Reason: "manual"}); err != nil {
		t.Fatalf("TransitionWith(audited) = %v", err)
	}
	if stored(t, ctx, payment) != Paid {
		t.Error("the payment isn't paid")
	}
}

func TestAnEmptyStateIsNotWritten(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	var unknown *states.UnknownStateError
	if err := model.Update(ctx, &payment, db.Values{"state": ""}); !errors.As(err, &unknown) {
		t.Errorf("Update to an empty state = %v, want an UnknownStateError", err)
	}
	payment.State = ""
	if err := model.Save(ctx, &payment); !errors.As(err, &unknown) {
		t.Errorf("Save of an empty state = %v, want an UnknownStateError", err)
	}
	payment.State = Pending
	if stored(t, ctx, payment) != Pending {
		t.Errorf("stored %q", stored(t, ctx, payment))
	}

	// Writes that don't hold a state, such as a raw expression, pass.
	if err := model.Update(ctx, &payment, db.Values{"amount": 200}); err != nil {
		t.Errorf("Update without a state = %v", err)
	}
}

func TestANewModelNeedsAStateWithoutADefault(t *testing.T) {
	ctx := newApp(t).Context()
	machine := states.New("state", paymentState).Allow(Pending, Paid)

	var unknown *states.UnknownStateError
	if err := machine.Creating(ctx, &Payment{}); !errors.As(err, &unknown) || unknown.State != "" {
		t.Errorf("Creating() = %v, want an UnknownStateError", err)
	}
	if err := machine.Creating(ctx, &Payment{State: Paid}); err != nil {
		t.Errorf("Creating(paid) = %v", err)
	}
}

func TestATransitionInsideATransactionUsesASavepoint(t *testing.T) {
	ctx := newApp(t).Context()
	refund := createPayment(t, ctx, 100, Paid)
	pay := createPayment(t, ctx, 100, "")

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := paymentStates.TransitionWith(ctx, &refund, Refunded, PaidToRefunded{Fail: true}); !errors.Is(err, errRefund) {
			t.Errorf("TransitionWith() = %v, want %v", err, errRefund)
		}

		// The failed transition rolled back to its savepoint only, so the
		// outer transaction goes on.
		return paymentStates.TransitionTo(ctx, &pay, Paid)
	})
	if err != nil {
		t.Fatal(err)
	}
	if stored(t, ctx, refund) != Paid || countRefunds(t, ctx) != 0 || stored(t, ctx, pay) != Paid {
		t.Errorf("refund %q with %d refunds, pay %q", stored(t, ctx, refund), countRefunds(t, ctx), stored(t, ctx, pay))
	}

	// When the outer transaction rolls back, so does the transition.
	cancel := createPayment(t, ctx, 100, "")
	_ = db.Transaction(ctx, func(ctx context.Context) error {
		if err := paymentStates.TransitionTo(ctx, &cancel, Paid); err != nil {
			t.Error(err)
		}

		return errors.New("roll back")
	})
	if stored(t, ctx, cancel) != Pending {
		t.Errorf("stored %q after the rollback", stored(t, ctx, cancel))
	}
}

func TestAChangedEventOfNilDispatchesNothing(t *testing.T) {
	var got []any
	client := newApp(t)
	machine := states.New("state", paymentState).Allow(Pending, Paid).
		ChangedEvent(func(e states.StateChanged[Payment, PaymentState]) any {
			got = append(got, e)
			return nil
		})
	payment := createPayment(t, client.Context(), 100, "")

	if err := machine.TransitionTo(client.Context(), &payment, Paid); err != nil {
		t.Fatalf("TransitionTo() = %v", err)
	}
	if len(got) != 1 || stored(t, client.Context(), payment) != Paid {
		t.Errorf("got %d events, stored %q", len(got), stored(t, client.Context(), payment))
	}
}
