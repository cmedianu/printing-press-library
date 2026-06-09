// Copyright 2026 Brian Wishan and contributors. Licensed under Apache-2.0. See LICENSE.

package cli

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/client"
	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/parser"
	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/store"
)

// gatherOrders returns enriched order summaries for the analytics commands.
//
// It prefers the local store (populated by `sync`): those rows are already
// enriched with total/date/status/items, so reads are instant, offline, and
// don't hammer Amazon (repeated live fetches are what trip Amazon's bot wall).
// When the store is empty it falls back to a live listing walk plus per-order
// enrichment so the commands still work without a prior sync.
func gatherOrders(ctx context.Context, c *client.Client, window string, maxPages int) ([]parser.OrderSummary, error) {
	if stored, err := loadStoredOrders(); err == nil && len(stored) > 0 {
		return filterOrdersByWindow(stored, window), nil
	}
	orders, err := fetchOrderListPages(ctx, c, window, maxPages)
	if err != nil {
		return nil, err
	}
	enrichOrdersFromInvoice(ctx, c, orders)
	return orders, nil
}

// loadStoredOrders reads every synced order row out of the local store.
func loadStoredOrders() ([]parser.OrderSummary, error) {
	db, err := store.OpenReadOnly(defaultDBPath("amazon-orders-pp-cli"))
	if err != nil {
		return nil, err
	}
	defer db.Close()

	raws, err := db.List("orders", 1<<30)
	if err != nil {
		return nil, err
	}
	out := make([]parser.OrderSummary, 0, len(raws))
	for _, r := range raws {
		var o parser.OrderSummary
		if json.Unmarshal(r, &o) == nil && o.OrderID != "" {
			out = append(out, o)
		}
	}
	return out, nil
}

// filterOrdersByWindow keeps orders whose placed date falls in the time window
// (year-YYYY, months-N, last30days). Undated orders (e.g. cancelled) and
// unrecognized / open-ended windows (archived, empty) are kept.
func filterOrdersByWindow(orders []parser.OrderSummary, window string) []parser.OrderSummary {
	start, end, ok := windowRange(window)
	if !ok {
		return orders
	}
	out := make([]parser.OrderSummary, 0, len(orders))
	for _, o := range orders {
		d := parseISODate(o.PlacedDate)
		if d.IsZero() {
			out = append(out, o)
			continue
		}
		if (start.IsZero() || !d.Before(start)) && (end.IsZero() || !d.After(end)) {
			out = append(out, o)
		}
	}
	return out
}

// windowRange converts a time-filter string into an inclusive [start, end]
// range. ok is false for open-ended / unknown windows (caller applies no filter).
func windowRange(window string) (time.Time, time.Time, bool) {
	now := time.Now()
	switch {
	case window == "" || window == "archived":
		return time.Time{}, time.Time{}, false
	case strings.HasPrefix(window, "year-"):
		y, err := strconv.Atoi(strings.TrimPrefix(window, "year-"))
		if err != nil {
			return time.Time{}, time.Time{}, false
		}
		return time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Date(y, 12, 31, 23, 59, 59, 0, time.UTC), true
	case window == "last30days":
		return now.AddDate(0, 0, -30), now, true
	case strings.HasPrefix(window, "months-"):
		n, err := strconv.Atoi(strings.TrimPrefix(window, "months-"))
		if err != nil || n <= 0 {
			return time.Time{}, time.Time{}, false
		}
		return now.AddDate(0, -n, 0), now, true
	default:
		return time.Time{}, time.Time{}, false
	}
}

func parseISODate(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}
	}
	return t
}
