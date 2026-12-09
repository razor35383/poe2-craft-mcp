package prices

import (
	"errors"
	"testing"
	"time"
)

const overviewFixture = `{
 "core": {"primary": "divine", "rates": {"exalted": 400, "chaos": 20}},
 "lines": [{"id": "body", "primaryValue": 0.05}, {"id": "nameless", "primaryValue": 1}, {"id": "zero", "primaryValue": 0}],
 "items": [{"id": "body", "name": "Greater Essence of the Body"}, {"id": "zero", "name": "Worthless"}]
}`

func TestParseOverview(t *testing.T) {
	now := time.Now()
	tb, err := parseOverview([]byte(overviewFixture), "Standard", now)
	if err != nil {
		t.Fatal(err)
	}
	if tb.ExPerDiv != 400 || tb.ChaosPerDiv != 20 || tb.League != "Standard" || !tb.FetchedAt.Equal(now) {
		t.Errorf("table header %+v", tb)
	}
	if v, ok := tb.Price("greater essence of the BODY"); !ok || v != 0.05 {
		t.Errorf("price = %v, %v; want 0.05", v, ok)
	}
	if _, ok := tb.Price("Worthless"); ok {
		t.Error("zero price should be dropped")
	}
	if v, _ := tb.Price("Divine Orb"); v != 1 {
		t.Errorf("divine = %v, want 1", v)
	}
}

func TestParseOverviewErrors(t *testing.T) {
	if _, err := parseOverview([]byte(`{"core":{"primary":"chaos"},"lines":[{"id":"a","primaryValue":1}]}`), "L", time.Now()); err == nil {
		t.Error("primary chaos should be rejected")
	}
	if _, err := parseOverview([]byte(`{"core":{"primary":"divine"},"lines":[]}`), "L", time.Now()); !errors.Is(err, errNoLines) {
		t.Errorf("empty lines: %v, want errNoLines", err)
	}
	if _, err := parseOverview([]byte(`not json`), "L", time.Now()); err == nil {
		t.Error("bad JSON should fail")
	}
}
