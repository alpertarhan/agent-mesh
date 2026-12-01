package studio

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestViewSessionsCarriesReportsTo(t *testing.T) {
	out := ViewSessions([]broker.SessionInfo{{ID: "w", ReportsTo: "lead"}, {ID: "x"}})
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].ReportsTo != "lead" || !strings.Contains(string(raw), `"reports_to":"lead"`) || strings.Count(string(raw), "reports_to") != 1 {
		t.Fatalf("reports_to: %s", raw)
	}
}
