package states_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	states "github.com/orhan17/laravel-model-states-go"
)

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()

	defer func() {
		if recover() == nil {
			t.Errorf("%s didn't panic", name)
		}
	}()
	f()
}

func TestConfigurationMistakesPanic(t *testing.T) {
	mustPanic(t, "New without a column", func() { states.New("", paymentState) })
	mustPanic(t, "New without a field", func() { states.New[Payment, PaymentState]("state", nil) })
	mustPanic(t, "Register of an empty state", func() { states.New("state", paymentState).Register("") })
	mustPanic(t, "Allow of an empty state", func() { states.New("state", paymentState).Allow(Pending, "") })
	mustPanic(t, "AllowUsing without a transition", func() { states.New("state", paymentState).AllowUsing(Pending, Paid, nil) })
	mustPanic(t, "DefaultTransition without a transition", func() { states.New("state", paymentState).DefaultTransition(nil) })
	mustPanic(t, "ChangedEvent without a function", func() { states.New("state", paymentState).ChangedEvent(nil) })
}

func TestStatesListsRegisteredStatesInOrder(t *testing.T) {
	want := []PaymentState{Pending, Paid, Failed, Refunded, Cancelled}
	if got := paymentStates.States(); !slices.Equal(got, want) {
		t.Fatalf("States() = %v, want %v", got, want)
	}

	paymentStates.States()[0] = "changed"
	if paymentStates.States()[0] != Pending {
		t.Fatal("States() returned the machine's own slice")
	}

	if !paymentStates.Has(Cancelled) || paymentStates.Has("bogus") {
		t.Fatal("Has doesn't follow the registered states")
	}
	if paymentStates.Column() != "state" {
		t.Fatalf("Column() = %q", paymentStates.Column())
	}
}

func TestDefaultState(t *testing.T) {
	if state, ok := paymentStates.DefaultState(); !ok || state != Pending {
		t.Fatalf("DefaultState() = %q, %v", state, ok)
	}
	if state, ok := states.New("state", paymentState).Register(Paid).DefaultState(); ok || state != "" {
		t.Fatalf("DefaultState() without a default = %q, %v", state, ok)
	}
}

func TestAllowsFollowsTheConfiguration(t *testing.T) {
	for _, tt := range []struct {
		from, to PaymentState
		want     bool
	}{
		{Pending, Paid, true},
		{Pending, Failed, true},
		{Paid, Refunded, true},
		{Paid, Pending, false},
		{Pending, Refunded, false},
		{Pending, Pending, false},
		{Cancelled, Paid, false},
		{"bogus", Paid, false},
	} {
		if got := paymentStates.Allows(tt.from, tt.to); got != tt.want {
			t.Errorf("Allows(%q, %q) = %v, want %v", tt.from, tt.to, got, tt.want)
		}
	}
}

func TestIgnoreSameStateAllowsStaying(t *testing.T) {
	machine := states.New("state", paymentState).Allow(Pending, Paid).IgnoreSameState()

	if !machine.Allows(Pending, Pending) || !machine.Allows(Paid, Paid) {
		t.Fatal("IgnoreSameState doesn't allow staying in a state")
	}
	if machine.Allows(Paid, Pending) {
		t.Fatal("IgnoreSameState allows another transition")
	}
}

func TestAllowAllAllowsEveryRegisteredPair(t *testing.T) {
	machine := states.New("state", paymentState).AllowAll().Register(Pending, Paid)
	machine.Register(Failed)

	for _, from := range machine.States() {
		for _, to := range machine.States() {
			if !machine.Allows(from, to) {
				t.Errorf("AllowAll doesn't allow %q to %q", from, to)
			}
		}
	}
	if machine.Allows(Pending, "bogus") || machine.Allows("bogus", Pending) {
		t.Fatal("AllowAll allows a state that isn't registered")
	}
}

func TestTheStateSerializesAsItsName(t *testing.T) {
	encoded, err := json.Marshal(Payment{ID: 7, State: Paid})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"state":"paid"`; !strings.Contains(string(encoded), want) {
		t.Fatalf("json = %s, want it to contain %s", encoded, want)
	}

	var decoded Payment
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.State != Paid {
		t.Fatalf("decoded state = %q", decoded.State)
	}
}
