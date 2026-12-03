package states_test

import (
	"errors"
	"testing"

	"go.laravel.com/db"
	"go.laravel.com/model"

	states "github.com/orhan17/laravel-model-states-go"
)

func TestCreateGivesTheDefaultState(t *testing.T) {
	ctx := newApp(t).Context()

	payment := createPayment(t, ctx, 100, "")

	if payment.State != Pending {
		t.Fatalf("state = %q, want %q", payment.State, Pending)
	}
	if state := stored(t, ctx, payment); state != Pending {
		t.Fatalf("stored state = %q, want %q", state, Pending)
	}
}

func TestCreateKeepsAGivenState(t *testing.T) {
	ctx := newApp(t).Context()

	payment := createPayment(t, ctx, 100, Paid)

	if state := stored(t, ctx, payment); state != Paid {
		t.Fatalf("stored state = %q, want %q", state, Paid)
	}
}

func TestCreateRefusesAnUnknownState(t *testing.T) {
	ctx := newApp(t).Context()

	payment := Payment{Amount: 100, State: "bogus"}
	err := model.Create(ctx, &payment)

	var unknown *states.UnknownStateError
	if !errors.As(err, &unknown) || unknown.State != "bogus" || unknown.Column != "state" || unknown.Model != "Payment" {
		t.Fatalf("Create() = %v, want an UnknownStateError", err)
	}
	if count, _ := model.Query[Payment]().Count(ctx); count != 0 {
		t.Fatalf("%d payments stored", count)
	}
}

func TestCreatingWithoutADefaultLeavesTheStateEmpty(t *testing.T) {
	machine := states.New("state", paymentState).Register(Pending)

	var payment Payment
	if err := machine.Creating(t.Context(), &payment); err != nil || payment.State != "" {
		t.Fatalf("Creating() = %v with state %q", err, payment.State)
	}
}

func TestUpdateRefusesAnUnknownState(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")
	bogus := "bogus"
	typed := PaymentState("bogus")

	for _, value := range []any{"bogus", PaymentState("bogus"), &bogus, &typed} {
		err := model.Update(ctx, &payment, db.Values{"state": value})

		var unknown *states.UnknownStateError
		if !errors.As(err, &unknown) || unknown.State != "bogus" {
			t.Fatalf("Update(%T) = %v, want an UnknownStateError", value, err)
		}
	}

	payment.State = "bogus"
	if err := model.Save(ctx, &payment); err == nil {
		t.Fatal("Save() wrote an unknown state")
	}
	if state := stored(t, ctx, payment); state != Pending {
		t.Fatalf("stored state = %q, want %q", state, Pending)
	}
}

func TestUpdateWritesAKnownState(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, "")

	if err := model.Update(ctx, &payment, db.Values{"state": Cancelled}); err != nil {
		t.Fatal(err)
	}
	if err := model.Update(ctx, &payment, db.Values{"amount": 200}); err != nil {
		t.Fatal(err)
	}
	if err := model.Update(ctx, &payment, db.Values{"state": ""}); err != nil {
		t.Fatal(err)
	}

	if state := stored(t, ctx, payment); state != "" {
		t.Fatalf("stored state = %q, want it empty", state)
	}
}

func TestTheStateIsReadBackFromTheDatabase(t *testing.T) {
	ctx := newApp(t).Context()
	payment := createPayment(t, ctx, 100, Refunded)

	found, err := model.Find[Payment](ctx, payment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if found.State != Refunded {
		t.Fatalf("state = %q, want %q", found.State, Refunded)
	}
}
