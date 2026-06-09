// Copyright 2026 Brian Wishan and contributors. Licensed under Apache-2.0. See LICENSE.

package parser

import "testing"

// detailFixture mirrors the structural shape of a current amazon.ca
// /your-orders/order-details (and /gp/css/summary/print.html) page:
//   - a <script> carrying the session token (ue_sid), order-ID-shaped, which a
//     whole-document text walk would grab instead of the real order;
//   - data-component hooks for orderId / orderDate / itemTitle / shipmentStatus;
//   - the charge-summary grid where each label and its amount sit in separate
//     columns (whitespace gap between "Grand Total:" and "$19.98");
//   - a footer credit-card promo /dp/ link that must NOT be read as a line item.
const detailFixture = `<html><head>
<script>var ue_sid = '143-8440915-8787300', ue_mid = 'A2EUQ1WTGCTBG2';
session = {id: "143-8440915-8787300"}; var x = "000-0000000-8675309";</script>
</head><body>
<div data-component="orderId"><span>Order number</span> <span>701-2026192-0189867</span></div>
<div data-component="orderDate"><span>Order placed</span></div>
<div data-component="orderDate"><span>May 12, 2026</span></div>
<div data-component="purchasedItems">
  <div data-component="itemImage"><a href="/dp/B073XGRR42?ref_=ppx_img"><img alt="img"></a></div>
  <div data-component="itemTitle"><a class="a-link-normal" href="/dp/B073XGRR42?ref_=ppx_title">Trekology ALUFT Ultralight Pillow</a></div>
</div>
<div data-component="shipmentStatus"><span>Delivered</span> <span>14 May</span></div>
<ul class="od-charge-summary">
  <li><div class="a-column a-span7"><span>Item(s) Subtotal:</span></div>
      <div class="a-column a-span5 od-line-item-row-content a-span-last">          <span> $17.84 </span></div></li>
  <li><div class="a-column a-span7"><span>Shipping &amp; Handling:</span></div>
      <div class="a-column a-span5 od-line-item-row-content a-span-last">          <span> $0.00 </span></div></li>
  <li><div class="a-column a-span7"><span>GST/HST:</span></div>
      <div class="a-column a-span5 od-line-item-row-content a-span-last">          <span> $0.89 </span></div></li>
  <li><div class="a-column a-span7"><span class="a-text-bold">Grand Total:</span></div>
      <div class="a-column a-span5 od-line-item-row-content a-span-last">          <span class="a-text-bold"> $19.98 </span></div></li>
</ul>
<div id="footer"><div role="heading">Amazon Payment Products</div>
  <ul><li><a href="/dp/B07MJM4F44?plattr=CACBCCFOOT">Amazon.ca Rewards Mastercard</a></li></ul>
</div>
</body></html>`

func TestParseOrderDetailCurrentMarkup(t *testing.T) {
	od, err := ParseOrderDetail([]byte(detailFixture), "https://www.amazon.ca", "701-2026192-0189867")
	if err != nil {
		t.Fatalf("ParseOrderDetail: %v", err)
	}
	if od.OrderID != "701-2026192-0189867" {
		t.Errorf("OrderID = %q, want 701-2026192-0189867 (session id 143-… must not win)", od.OrderID)
	}
	if od.PlacedDate != "2026-05-12" {
		t.Errorf("PlacedDate = %q, want 2026-05-12", od.PlacedDate)
	}
	if od.Currency != "CAD" {
		t.Errorf("Currency = %q, want CAD (marketplace-derived)", od.Currency)
	}
	if od.GrandTotal != 19.98 {
		t.Errorf("GrandTotal = %v, want 19.98", od.GrandTotal)
	}
	if od.ItemSubtotal != 17.84 {
		t.Errorf("ItemSubtotal = %v, want 17.84", od.ItemSubtotal)
	}
	if od.TaxAmount != 0.89 {
		t.Errorf("TaxAmount = %v, want 0.89 (GST/HST)", od.TaxAmount)
	}
	if len(od.Items) != 1 || od.Items[0].ASIN != "B073XGRR42" {
		t.Fatalf("Items = %+v, want exactly [B073XGRR42] (footer Mastercard promo must be excluded)", od.Items)
	}
	if len(od.Shipments) == 0 || od.Shipments[0].Status != "Delivered" {
		t.Errorf("Shipments = %+v, want first status Delivered", od.Shipments)
	}
}

// TestParseOrderDetailPinFallback proves that with no requested ID, the parser
// resolves the order from the orderId data-component / visible text — never the
// session token echoed in <script>.
func TestParseOrderDetailPinFallback(t *testing.T) {
	od, err := ParseOrderDetail([]byte(detailFixture), "https://www.amazon.ca", "")
	if err != nil {
		t.Fatalf("ParseOrderDetail: %v", err)
	}
	if od.OrderID != "701-2026192-0189867" {
		t.Errorf("OrderID = %q, want 701-2026192-0189867 (not session id 143-8440915-8787300)", od.OrderID)
	}
}

// TestParseOrderDetailDigitalTotal covers digital (D01) orders, whose grand
// total label is "Total for this Order", not "Grand Total".
func TestParseOrderDetailDigitalTotal(t *testing.T) {
	html := `<html><head><script>var ue_sid='143-8440915-8787300';</script></head><body>
<div data-component="orderId"><span>D01-6714721-4915408</span></div>
<div data-component="orderDate"><span>June 6, 2026</span></div>
<div data-component="itemTitle"><a href="/dp/B09TWVB57D">Paramount+</a></div>
<ul><li><div><span>Item(s) Subtotal:</span></div><div class="od-line-item-row-content">   <span>$11.99</span></div></li>
<li><div><span class="a-text-bold">Total for this Order:</span></div><div class="od-line-item-row-content">   <span>$13.43</span></div></li></ul>
</body></html>`
	od, err := ParseOrderDetail([]byte(html), "https://www.amazon.ca", "D01-6714721-4915408")
	if err != nil {
		t.Fatalf("ParseOrderDetail: %v", err)
	}
	if od.OrderID != "D01-6714721-4915408" {
		t.Errorf("OrderID = %q", od.OrderID)
	}
	if od.GrandTotal != 13.43 {
		t.Errorf("GrandTotal = %v, want 13.43 (digital 'Total for this Order' label)", od.GrandTotal)
	}
	if od.PlacedDate != "2026-06-06" {
		t.Errorf("PlacedDate = %q, want 2026-06-06", od.PlacedDate)
	}
}

// TestParseOrderDetailCancelled covers a cancelled order, whose detail page is
// near-empty: it should be labeled Cancelled rather than looking like a parse
// failure.
func TestParseOrderDetailCancelled(t *testing.T) {
	html := `<html><body><div id="main">Your order was cancelled. Continue shopping</div>
<div id="footer"><a href="/your-orders">Cancelled orders</a></div></body></html>`
	od, err := ParseOrderDetail([]byte(html), "https://www.amazon.ca", "701-9842861-6277825")
	if err != nil {
		t.Fatalf("ParseOrderDetail: %v", err)
	}
	if od.GrandTotal != 0 {
		t.Errorf("GrandTotal = %v, want 0 (cancelled order has no charged total)", od.GrandTotal)
	}
	if len(od.Shipments) == 0 || od.Shipments[0].Status != "Cancelled" {
		t.Errorf("Shipments = %+v, want first status Cancelled", od.Shipments)
	}
}

func TestCurrencyForBaseURL(t *testing.T) {
	tests := map[string]string{
		"https://www.amazon.ca":    "CAD",
		"https://www.amazon.com":   "USD",
		"https://www.amazon.co.uk": "GBP",
		"https://www.amazon.de":    "EUR",
		"https://www.amazon.co.jp": "JPY",
		"":                         "USD",
	}
	for base, want := range tests {
		if got := CurrencyForBaseURL(base); got != want {
			t.Errorf("CurrencyForBaseURL(%q) = %q, want %q", base, got, want)
		}
	}
}
