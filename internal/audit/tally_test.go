package audit_test

import (
	"testing"

	"digitalwallet/internal/audit"
)

func event(t *testing.T, id, kind, currency, amount string) audit.Event {
	t.Helper()
	e, err := audit.Parse([]byte(`{"transfer_id":"` + id + `","kind":"` + kind + `","currency":"` + currency + `","amount":` + amount + `,"schema_version":1}`))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestParse(t *testing.T) {
	e, err := audit.Parse([]byte(`{"transfer_id":"t1","kind":"transfer","currency":"EUR","amount":1250,"schema_version":1,"extra":true}`))
	if err != nil || e.TransferID != "t1" || e.Kind != "transfer" || e.Currency != "EUR" || e.Amount.String() != "1250" || e.SchemaVersion != 1 {
		t.Errorf("Parse = %+v, %v", e, err)
	}
	for name, bad := range map[string]string{
		"not json":    `nope`,
		"no transfer": `{"kind":"transfer","currency":"EUR","amount":1}`,
		"no kind":     `{"transfer_id":"t","currency":"EUR","amount":1}`,
		"no currency": `{"transfer_id":"t","kind":"transfer","amount":1}`,
	} {
		if _, err := audit.Parse([]byte(bad)); err == nil {
			t.Errorf("%s: Parse accepted %s", name, bad)
		}
	}
}

func TestTallyCountsAndSortsTotals(t *testing.T) {
	tally := audit.NewTally(10)
	for _, e := range []audit.Event{
		event(t, "a", "transfer", "EUR", "1000"),
		event(t, "b", "transfer", "EUR", "250"),
		event(t, "c", "top_up", "EUR", "5000"),
		event(t, "d", "transfer", "AED", "7"),
	} {
		if counted, err := tally.Add(e); !counted || err != nil {
			t.Fatalf("Add(%s) = %v, %v", e.TransferID, counted, err)
		}
	}
	want := []audit.Total{
		{Currency: "AED", Kind: "transfer", Count: 1, Units: 7},
		{Currency: "EUR", Kind: "top_up", Count: 1, Units: 5000},
		{Currency: "EUR", Kind: "transfer", Count: 2, Units: 1250},
	}
	got := tally.Totals()
	if len(got) != len(want) {
		t.Fatalf("Totals = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("total %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRepeatedEventCountsOnce(t *testing.T) {
	tally := audit.NewTally(10)
	first := event(t, "a", "transfer", "EUR", "100")
	if counted, _ := tally.Add(first); !counted {
		t.Fatal("the first delivery was not counted")
	}
	if counted, err := tally.Add(first); counted || err != nil {
		t.Errorf("the repeat = %v, %v; want ignored without error", counted, err)
	}
	if got := tally.Totals(); len(got) != 1 || got[0].Count != 1 || got[0].Units != 100 {
		t.Errorf("Totals = %+v", got)
	}
}

func TestOnlyTheLastTransfersAreRemembered(t *testing.T) {
	tally := audit.NewTally(2)
	for _, id := range []string{"a", "b", "c"} {
		tally.Add(event(t, id, "transfer", "EUR", "1"))
	}
	if counted, _ := tally.Add(event(t, "c", "transfer", "EUR", "1")); counted {
		t.Error("a recent transfer was counted twice")
	}
	if counted, _ := tally.Add(event(t, "a", "transfer", "EUR", "1")); !counted {
		t.Error("a transfer past the memory limit was not counted; the memory must stay bounded")
	}
}

func TestAmountMustBeAWholeNumber(t *testing.T) {
	tally := audit.NewTally(10)
	for _, amount := range []string{"12.5", `"x"`} {
		e, err := audit.Parse([]byte(`{"transfer_id":"t","kind":"transfer","currency":"EUR","amount":` + amount + `}`))
		if err != nil {
			continue // rejected earlier is fine
		}
		if counted, err := tally.Add(e); counted || err == nil {
			t.Errorf("amount %s: Add = %v, %v; want an error", amount, counted, err)
		}
	}
	if got := tally.Totals(); len(got) != 0 {
		t.Errorf("a bad event changed the totals: %+v", got)
	}
}
