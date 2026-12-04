package states_test

import (
	"context"
	"errors"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	states "github.com/orhan17/laravel-model-states-go"
)

// PaymentState is the state of a payment.
type PaymentState string

const (
	Pending   PaymentState = "pending"
	Paid      PaymentState = "paid"
	Failed    PaymentState = "failed"
	Refunded  PaymentState = "refunded"
	Cancelled PaymentState = "cancelled"
)

// Payment is the model the tests move between states.
type Payment struct {
	ID           int64        `json:"id"`
	Amount       int64        `json:"amount"`
	State        PaymentState `json:"state"`
	ErrorMessage *string      `json:"error_message"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

func (p *Payment) Creating(ctx context.Context) error {
	return paymentStates.Creating(ctx, p)
}

func (p *Payment) Updating(ctx context.Context, values db.Values) error {
	return paymentStates.Updating(ctx, p, values)
}

// Refund is a row that the refund transition writes next to the payment.
type Refund struct {
	ID        int64     `json:"id"`
	PaymentID int64     `json:"payment_id"`
	Amount    int64     `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func paymentState(p *Payment) *PaymentState {
	return &p.State
}

// paymentStates is the machine of Payment.State:
// pending -> paid -> refunded, and pending -> failed.
var paymentStates = states.New("state", paymentState).
	Default(Pending).
	Allow(Pending, Paid).
	AllowUsing(Pending, Failed, PendingToFailed{Message: "Payment failed"}).
	AllowUsing(Paid, Refunded, PaidToRefunded{}).
	Register(Cancelled)

// PendingToFailed stores why a payment failed.
type PendingToFailed struct {
	Message string
}

func (t PendingToFailed) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	return db.Values{"error_message": t.Message}, nil
}

var errRefund = errors.New("the refund provider is down")

// PaidToRefunded stores a refund row, and refuses payments of nothing.
type PaidToRefunded struct {
	// Fail makes Handle fail after it wrote the refund row.
	Fail bool
}

func (t PaidToRefunded) CanTransition(ctx context.Context, p *Payment, from, to PaymentState) bool {
	return p.Amount > 0
}

func (t PaidToRefunded) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	refund := Refund{PaymentID: p.ID, Amount: p.Amount}
	if err := model.Create(ctx, &refund); err != nil {
		return nil, err
	}
	if t.Fail {
		return nil, errRefund
	}

	return nil, nil
}

// Silent is a default transition that carries data to listeners.
type Silent struct {
	states.DefaultTransition[Payment, PaymentState]
	Quiet bool
}

// changesModel breaks the rule that Handle returns its columns.
type changesModel struct{}

func (changesModel) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	message := "set on the model"
	p.ErrorMessage = &message

	return nil, nil
}

// paymentForm is request input with a state.
type paymentForm struct {
	State PaymentState `json:"state"`
}

func (f *paymentForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.State, paymentStates.Rule()))
}

// nullableForm is request input with a state that may be null.
type nullableForm struct {
	State *string `json:"state"`
}

func (f *nullableForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.State, paymentStates.Rule().Nullable()))
}

func createTables(ctx context.Context) error {
	err := schema.Create(ctx, "payments", func(table *schema.Blueprint) {
		table.ID()
		table.BigInteger("amount")
		table.String("state")
		table.String("error_message").Nullable()
		table.Timestamps()
	})
	if err != nil {
		return err
	}

	return schema.Create(ctx, "refunds", func(table *schema.Blueprint) {
		table.ID()
		table.BigInteger("payment_id")
		table.BigInteger("amount")
		table.Timestamps()
	})
}

func validated[F any](r *web.Request) *web.Response {
	if _, err := r.Validate[F](); err != nil {
		return web.Fail(err)
	}

	return web.Text("ok")
}

// newApp builds an application with the payments tables and routes that
// validate a state.
func newApp(t testing.TB, listeners ...laravel.Listener) *laraveltest.Client {
	t.Helper()

	return newAppOn(t, "sqlite::memory:", laraveltest.RefreshDatabase, listeners...)
}

// newAppOn is newApp on the database at url, with refresh to prepare it.
func newAppOn(t testing.TB, url string, refresh laraveltest.Option, listeners ...laravel.Listener) *laraveltest.Client {
	t.Helper()

	return laraveltest.New(t, laravel.Options{
		Drivers:    []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Listeners:  listeners,
		Migrations: []db.Migration{{Name: "0001_01_01_000000_create_payments_table", Run: createTables}},
		Routes: laravel.Routes{
			API: func(route *routing.Router, _ *config.Config) {
				route.Post("/payments", validated[paymentForm])
				route.Post("/nullable", validated[nullableForm])
			},
		},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": url}), refresh)
}

// createPayment stores a payment of amount in state, or in the default
// state when state is empty.
func createPayment(t testing.TB, ctx context.Context, amount int64, state PaymentState) Payment {
	t.Helper()

	payment := Payment{Amount: amount, State: state}
	if err := model.Create(ctx, &payment); err != nil {
		t.Fatal(err)
	}

	return payment
}

// stored returns the state in payment's row.
func stored(t testing.TB, ctx context.Context, payment Payment) PaymentState {
	t.Helper()

	fresh, err := model.Fresh(ctx, &payment)
	if err != nil {
		t.Fatal(err)
	}

	return fresh.State
}

func countRefunds(t testing.TB, ctx context.Context) int {
	t.Helper()

	count, err := model.Query[Refund]().Count(ctx)
	if err != nil {
		t.Fatal(err)
	}

	return count
}
