package states_test

import (
	"testing"

	"go.laravel.com/validation"
)

func TestRuleChecksAFilledStruct(t *testing.T) {
	ctx := newApp(t).Context()

	for _, tt := range []struct {
		state PaymentState
		valid bool
	}{
		{Paid, true},
		{Cancelled, true},
		{"bogus", false},
		{"", false},
	} {
		form := paymentForm{State: tt.state}
		failed, err := validation.Validate(ctx, &form)
		if err != nil {
			t.Fatal(err)
		}
		if valid := len(failed) == 0; valid != tt.valid {
			t.Errorf("Validate(%q) valid = %v, want %v", tt.state, valid, tt.valid)
		}
	}
}

func TestRuleChecksRequestInput(t *testing.T) {
	client := newApp(t)

	client.PostJSON("/api/payments", map[string]any{"state": "paid"}).AssertValid("state")
	client.PostJSON("/api/payments", map[string]any{}).AssertValid("state")
	client.PostJSON("/api/payments", map[string]any{"state": "bogus"}).
		AssertInvalid("state").
		AssertInvalidMessage("state", "The selected state is invalid.")
	client.PostJSON("/api/payments", map[string]any{"state": nil}).AssertInvalid("state")
	client.PostJSON("/api/payments", map[string]any{"state": ""}).AssertInvalid("state")
}

func TestNullableRulePassesNullButNotEmpty(t *testing.T) {
	client := newApp(t)

	client.PostJSON("/api/nullable", map[string]any{"state": nil}).AssertValid("state")
	// Request input turns an empty string into null, as Laravel's
	// ConvertEmptyStringsToNull middleware does.
	client.PostJSON("/api/nullable", map[string]any{"state": ""}).AssertValid("state")
	client.PostJSON("/api/nullable", map[string]any{"state": "refunded"}).AssertValid("state")
	client.PostJSON("/api/nullable", map[string]any{"state": "bogus"}).AssertInvalid("state")
}

func TestNullableRuleFailsAnEmptyStringInAStruct(t *testing.T) {
	ctx := newApp(t).Context()
	empty := ""

	for _, tt := range []struct {
		state *string
		valid bool
	}{
		{nil, true},
		{&empty, false},
	} {
		failed, err := validation.Validate(ctx, &nullableForm{State: tt.state})
		if err != nil {
			t.Fatal(err)
		}
		if valid := len(failed) == 0; valid != tt.valid {
			t.Errorf("Validate(%v) valid = %v, want %v", tt.state, valid, tt.valid)
		}
	}
}
