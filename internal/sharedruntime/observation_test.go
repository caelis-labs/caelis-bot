package sharedruntime

import (
	"testing"
	"time"
)

func TestObservationBudgetIsFiniteAndExplicitlyReset(t *testing.T) {
	var b ObservationBudget
	now := time.Unix(0, 0)
	calls := 0
	for second := range 100 {
		if b.Take(now.Add(time.Duration(second) * time.Second)) {
			calls++
		}
	}
	if calls != 3 {
		t.Fatal("unbounded observation", calls)
	}
	b.Reset()
	if !b.Take(now.Add(time.Hour)) {
		t.Fatal("explicit retry unavailable")
	}
	if b.Take(now.Add(time.Hour)) {
		t.Fatal("backoff ignored")
	}
}

func TestObservationYieldReturnsOnlyCurrentAttempt(t *testing.T) {
	var b ObservationBudget
	now := time.Unix(0, 0)
	if !b.Take(now) || !b.Take(now.Add(2*time.Second)) {
		t.Fatal("previous attempts were not reserved")
	}
	b.Yield()
	if !b.Take(now.Add(2*time.Second)) || !b.Take(now.Add(6*time.Second)) || b.Take(now.Add(time.Hour)) {
		t.Fatal("yield must preserve the first failure and allow one immediate retry")
	}
}
