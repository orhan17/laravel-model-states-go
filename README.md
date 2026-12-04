# Model states for Laravel Go

A port of [spatie/laravel-model-states](https://github.com/spatie/laravel-model-states) to [Laravel Go](https://laravel.com/go): state machines for your model columns, with transitions you allow, custom transition logic and a `StateChanged` event.

- States are constants of a named string type, stored as text and serialized to JSON by name
- A default state for new models, and errors for states you never registered
- Allowed transitions, `AllowAll` and `IgnoreSameState`
- Custom transitions that write their own columns and rows in the same database transaction, with guards that may refuse to run
- `TransitionTo` locks the row, so two requests can't both move a payment out of `pending`
- `CanTransitionTo` and `TransitionableStates` for your UI
- `WhereState` and `WhereNotState` query scopes, and a validation rule for request input

> **Status:** early release (`v0.x`). The API may change before `v1.0.0`; breaking changes will be listed in the release notes.

## Installation

```shell
go get github.com/orhan17/laravel-model-states-go
```

The package is a plain library: there is nothing to list in `bootstrap/app.go`. A state machine is a Go value next to your model, and the database, events and validation all come from the `context.Context` you pass in.

## Defining states

Give the state column a named string type with a constant per state, and describe its transitions with `states.New`:

```go
// models/payment.go
package models

import (
	"time"

	states "github.com/orhan17/laravel-model-states-go"
)

type PaymentState string

const (
	Pending  PaymentState = "pending"
	Paid     PaymentState = "paid"
	Failed   PaymentState = "failed"
	Refunded PaymentState = "refunded"
)

type Payment struct {
	ID           int64        `json:"id"`
	Amount       int64        `json:"amount"`
	State        PaymentState `json:"state"`
	ErrorMessage *string      `json:"error_message"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

var PaymentStates = states.New("state", func(p *Payment) *PaymentState { return &p.State }).
	Default(Pending).
	Allow(Pending, Paid).
	AllowUsing(Pending, Failed, PendingToFailed{}).
	AllowUsing(Paid, Refunded, PaidToRefunded{})
```

The column is a plain string column (`table.String("state")`). The machine registers every state that `Default`, `Allow` and `AllowUsing` name; add states without transitions with `Register`. `AllowAll()` allows every pair of registered states, and `IgnoreSameState()` lets a model "move" to the state it's already in.

Behavior that belongs to a state, like a color or a label, is a method on the type:

```go
func (s PaymentState) Color() string {
	switch s {
	case Paid:
		return "green"
	case Failed:
		return "red"
	}

	return "gray"
}
```

### Default state and unknown states

Call the machine from the model's hooks. `Creating` gives a new model the default state when it has none and refuses a state you never registered; `Updating` refuses to write one:

```go
func (p *Payment) Creating(ctx context.Context) error {
	return PaymentStates.Creating(ctx, p)
}

func (p *Payment) Updating(ctx context.Context, values db.Values) error {
	return PaymentStates.Updating(ctx, p, values)
}
```

```go
payment := models.Payment{Amount: 1500}
err := model.Create(r, &payment) // payment.State is "pending"
```

Both return a `*states.UnknownStateError` for a state like `"bogus"`, and for an empty one: `Updating` always, `Creating` when the machine has no default. A row without a state could never transition. Writing another registered state directly with `model.Update` is still allowed, as in the Laravel package; use transitions when the rules matter.

## Transitions

```go
err := models.PaymentStates.TransitionTo(r, &payment, models.Paid)
```

In one database transaction, `TransitionTo` locks the payment's row, checks that its stored state is still the one `payment` holds, runs the transition, writes the new state with `model.Update` and dispatches `states.StateChanged`. It returns:

- `*states.TransitionNotFoundError` when the machine doesn't allow the transition
- `*states.TransitionNotAllowedError` when the transition's guard refuses it
- `*states.UnknownStateError` for a state that isn't registered
- `*states.StaleStateError` when another request changed the state after you loaded the model
- any error from the transition itself or the database

When it fails, everything it wrote rolls back and `payment` is left as it was.

### Custom transitions

A transition that does more than write the new state implements `Handle`. It runs inside the transaction and returns the other columns to write:

```go
type PendingToFailed struct {
	Message string
}

func (t PendingToFailed) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	return db.Values{"error_message": t.Message}, nil
}
```

`Handle` may write other rows with `ctx`, and they roll back with the transition if anything fails. It must not change the model's fields: return the columns instead, and the machine writes them together with the state and reloads them onto the model (it returns `states.ErrModelChanged` otherwise). That check compares the model's fields, so it's shallow: a change inside a map, a slice or a pointed-to value goes unnoticed, and isn't undone if the transition fails.

A transition with a `CanTransition` method is a guard, like `canTransition` in the Laravel package:

```go
type PaidToRefunded struct{}

func (PaidToRefunded) CanTransition(ctx context.Context, p *Payment, from, to PaymentState) bool {
	return p.Amount > 0
}

func (PaidToRefunded) Handle(ctx context.Context, p *Payment, from, to PaymentState) (db.Values, error) {
	refund := Refund{PaymentID: p.ID, Amount: p.Amount}

	return nil, model.Create(ctx, &refund)
}
```

### Passing data to a transition

The Laravel package passes extra arguments of `transitionTo` to the transition. Here you pass the transition itself, filled in:

```go
err := models.PaymentStates.TransitionWith(r, &payment, models.Failed, models.PendingToFailed{Message: "Card declined"})
```

The transition must still be allowed, and it must be of the type of the pair's own transition, so its guard and logic always run. `TransitionWith(r, &payment, models.Refunded, models.Silent{})` on a pair configured with `PaidToRefunded` returns a `*states.TransitionMismatchError` instead of skipping the refund. A pointer and a value of the same struct are different types here.

Only pairs without a transition of their own take one of any type. To carry data to listeners on them, embed `states.DefaultTransition`:

```go
type Silent struct {
	states.DefaultTransition[Payment, PaymentState]
	Quiet bool
}

err := models.PaymentStates.TransitionWith(r, &payment, models.Paid, models.Silent{Quiet: true})
```

`DefaultTransition(t)` on the machine replaces the built-in transition for every pair without its own, like the package's `default_transition` setting. Those pairs then take only transitions of `t`'s type.

### What can happen next

```go
models.PaymentStates.CanTransitionTo(r, &payment, models.Refunded) // allowed, and the guard agrees
models.PaymentStates.TransitionableStates(r, &payment)            // []PaymentState{"paid", "failed"}
models.PaymentStates.Allows(models.Pending, models.Paid)           // the configuration only
```

`States()`, `DefaultState()`, `Has(state)` and `Column()` describe the machine.

## Events

After a transition writes the new state, it dispatches `states.StateChanged[M, S]` with the model, the column, `From`, `To` and the `Transition` that ran. Like model events, its listeners wait until the transaction commits; a listener registered with `laravel.ListenAtDispatch` runs inside it and can undo the transition by returning an error.

```go
func NotifyCustomer(ctx context.Context, e states.StateChanged[models.Payment, models.PaymentState]) error {
	if silent, ok := e.Transition.(models.Silent); ok && silent.Quiet {
		return nil
	}

	// Email e.Model's customer about e.To...

	return nil
}
```

The write also dispatches `model.Updated[Payment]` as usual. To dispatch your own event type instead of `StateChanged`, map it with `ChangedEvent`:

```go
PaymentStates.ChangedEvent(func(e states.StateChanged[Payment, PaymentState]) any {
	return events.PaymentMoved{PaymentID: e.Model.ID, To: e.To}
})
```

Return `nil` to dispatch nothing for a transition.

## Querying by state

`WhereState` and `WhereNotState` return query scopes:

```go
pending, err := model.Query[models.Payment]().
	Scope(models.PaymentStates.WhereState(models.Pending)).
	Get(r)

settled, err := model.Query[models.Payment]().
	Scope(models.PaymentStates.WhereNotState(models.Pending, models.Failed)).
	Get(r)
```

`Scope` joins a scope's conditions with `AND`. For `orWhereState`, pass the scope to `OrWhereGroup`:

```go
query.Scope(models.PaymentStates.WhereState(models.Paid)).
	OrWhereGroup(models.PaymentStates.WhereState(models.Refunded))
```

## Validating request input

`Rule()` passes registered states only:

```go
type UpdatePayment struct {
	State models.PaymentState `json:"state"`
}

func (f *UpdatePayment) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.State, rule.Required, models.PaymentStates.Rule()))
}
```

A field the request leaves out passes unless it's `rule.Required`. `null` or an empty string fails. `Rule().Nullable()` lets `null` through, like the Laravel package's `nullable()`; request input turns an empty string into `null` first, as Laravel's `ConvertEmptyStringsToNull` middleware does, but an empty string in a struct you validate yourself still fails.

## Testing

Run the package's tests with:

```shell
go test -race ./...
```

They use a payment model on an in-memory SQLite database (`pending -> paid -> refunded`, `pending -> failed`). The row lock only shows on a database server, so a test refunds one payment from 8 goroutines at once on PostgreSQL and MySQL when their URLs are set, as CI does:

```shell
MODEL_STATES_TEST_POSTGRES_URL=postgres://postgres:secret@localhost:5432/postgres?sslmode=disable \
MODEL_STATES_TEST_MYSQL_URL=mysql://root:secret@localhost:3306/app \
go test -race ./...
```

It drops and creates the `payments` and `refunds` tables there, so point it at a database for tests only. In your own tests, record the events with `eventtest`:

```go
events := eventtest.New(client)

err := models.PaymentStates.TransitionTo(client.Context(), &payment, models.Paid)

events.AssertDispatched(func(e states.StateChanged[models.Payment, models.PaymentState]) bool {
	return e.To == models.Paid
})
```

## Differences from the Laravel package

- **States are values, not classes.** A state is a string constant, stored by its value, so there is no `$name` alias, class name in the database, `getMorphClass` or `equals` (use `==`). Put a state's behavior in methods on its type.
- **Configuration:** a `states.Machine` per column instead of a cast and `config()` on an abstract state class. There is no directory discovery and no PHP attributes: the machine knows the states you name. Call `Allow` once per pair instead of passing an array of from states or `allowTransitions`.
- **Default state:** set by `Creating` when the model is created, not when it's instantiated, because Laravel Go models are plain structs. The model's hooks have to call the machine.
- **Transitions:** `Handle` returns the columns to write and the machine saves them with `model.Update` in a transaction, instead of the transition saving the model. Extra arguments go in the transition value passed to `TransitionWith`, which must be of the pair's own transition type, and services come from `ctx` instead of `handle()` injection.
- **Added:** `TransitionTo` locks the row and returns `*StaleStateError` if the state changed under it, and a failed transition leaves the model as it was.
- **Events:** `ChangedEvent` maps `StateChanged` to any event type, instead of a subclass of `StateChanged`. Dispatching needs an application context, like `event.Dispatch`.
- **Not ported:** `transitionableStateInstances`, `transitionableStatesCount` and `hasTransitionableStates` (use the slice and `len`), `getStates` and `getDefaultStates` on the model (use the machine's `States` and `DefaultState`), `orWhereState` and `orWhereNotState` (use `OrWhereGroup`), and column prefixes in scopes (unprefixed columns already refer to the model's table).
- **Validation:** the rule's message is Laravel's "The selected :attribute is invalid."

## Contributing

Contributions are welcome, from bug reports to the features of the Laravel package that aren't ported yet. If you use the package and miss something, open an issue or send a pull request. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to run the checks.

## License

MIT. See [LICENSE.md](LICENSE.md).
