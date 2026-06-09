// Copyright 2026 Brian Wishan and contributors. Licensed under Apache-2.0. See LICENSE.

package cli

import (
	"context"

	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/client"
	"github.com/mvanhorn/printing-press-library/library/commerce/amazon-orders/internal/parser"
	"github.com/spf13/cobra"
)

// PurchasedItem is one line item on one order, flattened for a "what did I buy"
// dump across many orders.
type PurchasedItem struct {
	OrderID    string  `json:"orderId"`
	PlacedDate string  `json:"placedDate,omitempty"`
	ASIN       string  `json:"asin,omitempty"`
	Title      string  `json:"title"`
	ProductURL string  `json:"productUrl,omitempty"`
	OrderTotal float64 `json:"orderTotal,omitempty"`
	Currency   string  `json:"currency,omitempty"`
}

// newOrdersItemsCmd dumps every purchased line item across recent orders.
func newOrdersItemsCmd(flags *rootFlags) *cobra.Command {
	var window string
	var maxPages int
	var maxOrders int

	cmd := &cobra.Command{
		Use:   "items",
		Short: "Dump every purchased line item across recent orders (one row per item).",
		Long: `Walks recent order history and emits a flat list of purchased line items
(order ID, placed date, ASIN, title, order total).

Amazon client-side-encrypts the order-history listing page, so item data lives
only on each order's detail page. This command therefore issues one request per
order (bounded by --max-orders). Scope the walk with --window to keep it cheap.`,
		Example:     "  amazon-orders-pp-cli orders items --window months-3 --json",
		Annotations: map[string]string{"pp:endpoint": "orders.items", "pp:method": "GET", "pp:path": "/your-orders/order-details", "mcp:read-only": "true"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if dryRunOK(flags) {
				return nil
			}
			c, err := flags.newClient()
			if err != nil {
				return err
			}
			orders, err := fetchOrderListPages(cmd.Context(), c, window, maxPages)
			if err != nil {
				return err
			}
			items := dumpPurchasedItems(cmd.Context(), c, orders, maxOrders)
			return printJSONFiltered(cmd.OutOrStdout(), items, flags)
		},
	}
	cmd.Flags().StringVar(&window, "window", defaultYearWindow(), "Time window to scan: year-YYYY, last30days, months-3, months-6, archived (defaults to the current calendar year).")
	cmd.Flags().IntVar(&maxPages, "max-pages", 12, "Maximum order-history pages to walk (10 orders/page).")
	cmd.Flags().IntVar(&maxOrders, "max-orders", 100, "Maximum orders to fetch detail for (one request each).")
	return cmd
}

// dumpPurchasedItems fetches each order's detail page and flattens its line
// items. Per-order failures are skipped, not fatal.
func dumpPurchasedItems(ctx context.Context, c *client.Client, orders []parser.OrderSummary, maxOrders int) []PurchasedItem {
	out := []PurchasedItem{}
	for i := range orders {
		if maxOrders > 0 && i >= maxOrders {
			break
		}
		if ctx.Err() != nil {
			break
		}
		o := orders[i]
		if o.OrderID == "" {
			continue
		}
		detail := fetchOrderDetail(c, o.OrderID)
		if detail == nil {
			continue
		}
		for _, it := range detail.Items {
			out = append(out, PurchasedItem{
				OrderID:    detail.OrderID,
				PlacedDate: detail.PlacedDate,
				ASIN:       it.ASIN,
				Title:      it.Title,
				ProductURL: it.ProductURL,
				OrderTotal: detail.GrandTotal,
				Currency:   detail.Currency,
			})
		}
	}
	return out
}

// fetchOrderDetail fetches and parses a single order's detail page. Returns nil
// on any fetch/parse error so callers can skip the order.
func fetchOrderDetail(c *client.Client, orderID string) *parser.OrderDetail {
	raw, err := c.Get("/your-orders/order-details", map[string]string{"orderID": orderID})
	if err != nil {
		return nil
	}
	detail, perr := parser.ParseOrderDetail(raw, c.BaseURL, orderID)
	if perr != nil {
		return nil
	}
	return detail
}
