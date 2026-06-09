// Copyright 2026 Brian Wishan and contributors. Licensed under Apache-2.0. See LICENSE.

package cli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/parser"
	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/store"

	_ "modernc.org/sqlite"
)

// TestSyncOrdersPersistence proves the persistence half of syncOrdersResource:
// an enriched OrderSummary marshals and upserts under its order ID, and reads
// back with total/placedDate/status intact — i.e. the store holds full order
// rows, not list-only (total 0, no date) rows.
func TestSyncOrdersPersistence(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer s.Close()

	enriched := parser.OrderSummary{
		OrderID:    "701-2026192-0189867",
		PlacedDate: "2026-05-12",
		Total:      19.98,
		Currency:   "CAD",
		Status:     "Delivered",
		ItemTitles: []string{"Trekology ALUFT Ultralight Pillow"},
		ASINs:      []string{"B073XGRR42"},
	}
	data, err := json.Marshal(enriched)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := s.Upsert("orders", enriched.OrderID, data); err != nil {
		t.Fatalf("upsert: %v", err)
	}

	raw, err := s.Get("orders", enriched.OrderID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	var got parser.OrderSummary
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.OrderID != enriched.OrderID || got.Total != 19.98 || got.PlacedDate != "2026-05-12" || got.Currency != "CAD" || got.Status != "Delivered" {
		t.Errorf("round-trip lost data: %+v", got)
	}
}
