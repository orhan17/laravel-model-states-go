package states_test

import (
	"context"
	"errors"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/eventtest"

	states "github.com/orhan17/laravel-model-states-go"
)

type paymentChanged = states.StateChanged[Payment, PaymentState]

func TestTransitionDispatchesStateChanged(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")
	events := eventtest.New(client)

	if err := paymentStates.TransitionTo(ctx, &payment, Paid); err != nil {
		t.Fatal(err)
	}

	events.AssertDispatchedTimes[paymentChanged](1)
	events.AssertDispatched(func(e paymentChanged) bool {
		_, isDefault := e.Transition.(states.DefaultTransition[Payment, PaymentState])

		return e.From == Pending && e.To == Paid && e.Column == "state" && e.Model.ID == payment.ID && e.Model.State == Paid && isDefault
	})
}

func TestCustomTransitionReachesListeners(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")
	events := eventtest.New(client)

	if err := paymentStates.TransitionWith(ctx, &payment, Paid, Silent{Quiet: true}); err != nil {
		t.Fatal(err)
	}

	events.AssertDispatched(func(e paymentChanged) bool {
		silent, ok := e.Transition.(Silent)

		return ok && silent.Quiet
	})
}

func TestDefaultTransitionReplacesTheBuiltInOne(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")
	machine := states.New("state", paymentState).Allow(Pending, Paid).DefaultTransition(Silent{Quiet: true})
	events := eventtest.New(client)

	if err := machine.TransitionTo(ctx, &payment, Paid); err != nil {
		t.Fatal(err)
	}

	events.AssertDispatched(func(e paymentChanged) bool {
		silent, ok := e.Transition.(Silent)

		return ok && silent.Quiet
	})
}

func TestIgnoredSameStateStillDispatches(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")
	machine := states.New("state", paymentState).Allow(Pending, Paid).IgnoreSameState()
	events := eventtest.New(client)

	if err := machine.TransitionTo(ctx, &payment, Pending); err != nil {
		t.Fatal(err)
	}

	events.AssertDispatched(func(e paymentChanged) bool { return e.From == Pending && e.To == Pending })
}

// PaymentMoved is an application's own state changed event.
type PaymentMoved struct {
	PaymentID int64
	To        PaymentState
}

func TestChangedEventReplacesTheEvent(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")
	machine := states.New("state", paymentState).Allow(Pending, Paid).ChangedEvent(func(e paymentChanged) any {
		return PaymentMoved{PaymentID: e.Model.ID, To: e.To}
	})
	events := eventtest.New(client)

	if err := machine.TransitionTo(ctx, &payment, Paid); err != nil {
		t.Fatal(err)
	}

	events.AssertDispatched(func(e PaymentMoved) bool { return e.PaymentID == payment.ID && e.To == Paid })
	events.AssertNotDispatched[paymentChanged]()
}

func TestAFailedTransitionDispatchesNothing(t *testing.T) {
	client := newApp(t)
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, Paid)
	events := eventtest.New(client)

	_ = paymentStates.TransitionTo(ctx, &payment, Pending)
	_ = paymentStates.TransitionWith(ctx, &payment, Refunded, PaidToRefunded{Fail: true})

	events.AssertNotDispatched[paymentChanged]()
}

func TestListenersRunAfterTheTransactionCommits(t *testing.T) {
	var seen []PaymentState
	client := newApp(t, laravel.Listen(func(ctx context.Context, e paymentChanged) error {
		seen = append(seen, e.To)

		return nil
	}))
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")

	err := db.Transaction(ctx, func(ctx context.Context) error {
		if err := paymentStates.TransitionTo(ctx, &payment, Paid); err != nil {
			return err
		}
		if len(seen) != 0 {
			t.Error("a listener ran before the transaction committed")
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(seen) != 1 || seen[0] != Paid {
		t.Fatalf("listener saw %v", seen)
	}
}

func TestAListenerInTheTransactionCanUndoIt(t *testing.T) {
	refused := errors.New("no failed payments today")
	client := newApp(t, laravel.ListenAtDispatch(func(ctx context.Context, e paymentChanged) error {
		if e.To == Failed {
			return refused
		}

		return nil
	}))
	ctx := client.Context()
	payment := createPayment(t, ctx, 100, "")

	if err := paymentStates.TransitionTo(ctx, &payment, Failed); !errors.Is(err, refused) {
		t.Fatalf("TransitionTo() = %v, want %v", err, refused)
	}

	if payment.State != Pending || payment.ErrorMessage != nil {
		t.Fatalf("the undone transition left the payment as %+v", payment)
	}
	if stored(t, ctx, payment) != Pending {
		t.Fatal("the undone transition stayed in the database")
	}
}
