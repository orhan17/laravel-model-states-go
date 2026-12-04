package states_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/schema"

	states "github.com/orhan17/laravel-model-states-go"
)

// These tests run on real database servers when their URLs are set:
//
//	MODEL_STATES_TEST_POSTGRES_URL=postgres://postgres:secret@localhost:5432/postgres?sslmode=disable
//	MODEL_STATES_TEST_MYSQL_URL=mysql://root:secret@localhost:3306/app
//
// The tests drop and create the payments and refunds tables in that
// database, so point them at one for tests only.

func TestTheRowLockOnPostgres(t *testing.T) {
	testRowLock(t, os.Getenv("MODEL_STATES_TEST_POSTGRES_URL"))
}

func TestTheRowLockOnMySQL(t *testing.T) {
	testRowLock(t, os.Getenv("MODEL_STATES_TEST_MYSQL_URL"))
}

// testRowLock refunds one payment from several requests at once. SQLite
// writes one transaction at a time, so only a server shows that the row lock
// lets exactly one of them through.
func testRowLock(t *testing.T, url string) {
	if url == "" {
		t.Skip("no database server URL set")
	}

	// RefreshDatabase would run every request in one test transaction,
	// one statement at a time, so the tables are made by hand instead.
	client := newAppOn(t, url, laraveltest.Env(nil))
	ctx := client.Context()
	dropTables := func(ctx context.Context) {
		for _, table := range []string{"payments", "refunds"} {
			if err := schema.DropIfExists(ctx, table); err != nil {
				t.Error(err)
			}
		}
	}
	dropTables(ctx)
	t.Cleanup(func() { dropTables(context.WithoutCancel(ctx)) })
	if err := createTables(ctx); err != nil {
		t.Fatal(err)
	}
	created := createPayment(t, ctx, 100, Paid)

	const requests = 8
	errs := make([]error, requests)
	// Every request loads the paid payment before any of them moves it.
	var loaded, start, done sync.WaitGroup
	loaded.Add(requests)
	start.Add(1)
	for i := range requests {
		done.Go(func() {
			payment, err := model.Find[Payment](ctx, created.ID)
			loaded.Done()
			if err != nil {
				errs[i] = err
				return
			}
			start.Wait()
			errs[i] = paymentStates.TransitionTo(ctx, &payment, Refunded)
		})
	}
	loaded.Wait()
	start.Done()
	done.Wait()

	succeeded, stale := 0, 0
	for _, err := range errs {
		var staleErr *states.StaleStateError
		switch {
		case err == nil:
			succeeded++
		case errors.As(err, &staleErr):
			stale++
		default:
			t.Errorf("TransitionTo() = %v", err)
		}
	}
	if succeeded != 1 || stale != requests-1 {
		t.Errorf("%d succeeded and %d were stale, want 1 and %d", succeeded, stale, requests-1)
	}
	if got := countRefunds(t, ctx); got != 1 {
		t.Errorf("%d refunds, want 1", got)
	}
	if got := stored(t, ctx, created); got != Refunded {
		t.Errorf("stored %q", got)
	}
}
