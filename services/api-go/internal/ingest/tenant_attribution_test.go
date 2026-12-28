package ingest

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/audit"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/bars"
	"github.com/mahi80/MarketPulse-AI/services/api-go/internal/marketcal"
)

func TestRunPersistsTrustedTenantAttribution(t *testing.T) {
	dir := t.TempDir()
	store := bars.New(filepath.Join(dir, "bars"))
	auditBuf := &bytes.Buffer{}
	svc := New(store, marketcal.New(nil), audit.New(auditBuf), dir)
	now := time.Date(2026, 4, 28, 13, 0, 0, 0, time.UTC)
	svc.now = func() time.Time {
		now = now.Add(time.Second)
		return now
	}
	req, _ := acceptedRequest()
	const tenantID = "ten-20261228T100000Z-bbbbbbbb"
	req.TenantID = tenantID
	req.Actor = "desk"

	rep, err := svc.Run(req)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	rec, err := svc.Receipt(rep.ReceiptID)
	if err != nil {
		t.Fatalf("receipt: %v", err)
	}
	if rec.TenantID != tenantID {
		t.Fatalf("receipt attribution = %q, want %q", rec.TenantID, tenantID)
	}
	summaries, err := svc.Receipts()
	if err != nil {
		t.Fatalf("receipts: %v", err)
	}
	if len(summaries) != 1 || summaries[0].TenantID != tenantID {
		t.Fatalf("receipt summary attribution = %+v", summaries)
	}
	files := journalFiles(t, svc)
	if len(files) != 1 {
		t.Fatalf("journal files = %v", files)
	}
	j := loadJournal(t, files[0])
	if j.TenantID != tenantID {
		t.Fatalf("journal tenant = %q, want %q", j.TenantID, tenantID)
	}

	var found bool
	for _, line := range bytes.Split(bytes.TrimSpace(auditBuf.Bytes()), []byte("\n")) {
		var ev audit.Event
		if err := json.Unmarshal(line, &ev); err != nil {
			t.Fatalf("audit json: %v", err)
		}
		if ev.Action != "dataset_ingested" {
			continue
		}
		found = true
		if ev.TenantID != tenantID || ev.Actor != "desk" || ev.Resource != "POST /api/v1/ingestions/run" || ev.TxID != j.TxID {
			t.Fatalf("ingestion audit event = %+v, want tenant=%q actor=desk tx=%q", ev, tenantID, j.TxID)
		}
	}
	if !found {
		t.Fatalf("missing dataset_ingested audit event: %s", auditBuf.String())
	}
}
