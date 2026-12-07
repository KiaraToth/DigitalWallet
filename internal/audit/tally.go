// Package audit is what the example event consumer does with transfer events: drop repeats and keep running totals.
package audit

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Event is the part of a transfer.posted event the audit uses.
type Event struct {
	TransferID    string      `json:"transfer_id"`
	Kind          string      `json:"kind"`
	Currency      string      `json:"currency"`
	Amount        json.Number `json:"amount"`
	SchemaVersion int         `json:"schema_version"`
}

func Parse(value []byte) (Event, error) {
	var event Event
	if err := json.Unmarshal(value, &event); err != nil {
		return Event{}, err
	}
	if event.TransferID == "" || event.Kind == "" || event.Currency == "" {
		return Event{}, fmt.Errorf("the event has no transfer_id, kind or currency")
	}
	return event, nil
}

// Total is what one kind of transfer added up to in one currency, in the currency's smallest unit.
type Total struct {
	Currency string
	Kind     string
	Count    int64
	Units    int64
}

// Tally keeps running totals and remembers the last transfers it saw, so an event delivered twice counts once.
type Tally struct {
	remember int
	seen     map[string]bool
	order    []string
	totals   map[[2]string]*Total
}

// NewTally remembers the last `remember` transfer IDs.
func NewTally(remember int) *Tally {
	return &Tally{remember: remember, seen: map[string]bool{}, totals: map[[2]string]*Total{}}
}

// Add counts the event and returns false, without counting, if it was seen before.
func (t *Tally) Add(event Event) (counted bool, err error) {
	units, err := event.Amount.Int64()
	if err != nil {
		return false, fmt.Errorf("transfer %s: the amount %q is not a whole number", event.TransferID, event.Amount)
	}
	if t.seen[event.TransferID] {
		return false, nil
	}
	t.seen[event.TransferID] = true
	t.order = append(t.order, event.TransferID)
	if len(t.order) > t.remember {
		delete(t.seen, t.order[0])
		t.order = t.order[1:]
	}

	key := [2]string{event.Currency, event.Kind}
	total := t.totals[key]
	if total == nil {
		total = &Total{Currency: event.Currency, Kind: event.Kind}
		t.totals[key] = total
	}
	total.Count++
	total.Units += units
	return true, nil
}

// Totals lists the running totals, by currency and then kind.
func (t *Tally) Totals() []Total {
	totals := make([]Total, 0, len(t.totals))
	for _, total := range t.totals {
		totals = append(totals, *total)
	}
	slices.SortFunc(totals, func(a, b Total) int {
		if a.Currency != b.Currency {
			return compare(a.Currency, b.Currency)
		}
		return compare(a.Kind, b.Kind)
	})
	return totals
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
