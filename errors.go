package states

import "fmt"

// UnknownStateError is returned for a state that isn't registered on the
// column's machine, by a transition to it or by a write of it.
type UnknownStateError struct {
	Model  string
	Column string
	State  string
}

func (e *UnknownStateError) Error() string {
	return fmt.Sprintf("states: %q is not a state of %s.%s", e.State, e.Model, e.Column)
}

// TransitionNotFoundError is returned for a transition that the column's
// machine doesn't allow.
type TransitionNotFoundError struct {
	Model  string
	Column string
	From   string
	To     string
}

func (e *TransitionNotFoundError) Error() string {
	return fmt.Sprintf("states: %s.%s may not go from %q to %q", e.Model, e.Column, e.From, e.To)
}

// TransitionNotAllowedError is returned when a transition's [Guard] refuses
// to run it.
type TransitionNotAllowedError struct {
	Model  string
	Column string
	From   string
	To     string
}

func (e *TransitionNotAllowedError) Error() string {
	return fmt.Sprintf("states: the transition of %s.%s from %q to %q refused to run", e.Model, e.Column, e.From, e.To)
}

// StaleStateError is returned when the stored state of a model is no longer
// the state the model was loaded with, because another request moved it
// first. Reload the model and decide again.
type StaleStateError struct {
	Model    string
	Column   string
	Expected string
	Stored   string
}

func (e *StaleStateError) Error() string {
	return fmt.Sprintf("states: %s.%s is %q in the database, not %q", e.Model, e.Column, e.Stored, e.Expected)
}

// TransitionMismatchError is returned by [Machine.TransitionWith] for a
// transition of another type than the pair's own, which would skip the
// pair's guard and logic. Want and Got are the two types.
type TransitionMismatchError struct {
	Model  string
	Column string
	From   string
	To     string
	Want   string
	Got    string
}

func (e *TransitionMismatchError) Error() string {
	return fmt.Sprintf("states: %s.%s goes from %q to %q with a %s, not a %s", e.Model, e.Column, e.From, e.To, e.Want, e.Got)
}
