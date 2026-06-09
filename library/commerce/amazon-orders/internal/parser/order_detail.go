package parser

import (
	"strings"

	"golang.org/x/net/html"
)

// OrderItem is one line item on an order-detail page.
type OrderItem struct {
	ASIN       string  `json:"asin,omitempty"`
	Title      string  `json:"title"`
	Quantity   int     `json:"quantity,omitempty"`
	UnitPrice  float64 `json:"unitPrice,omitempty"`
	Seller     string  `json:"seller,omitempty"`
	Condition  string  `json:"condition,omitempty"`
	ProductURL string  `json:"productUrl,omitempty"`
}

// ShipmentSummary is one box / parcel within an order.
type ShipmentSummary struct {
	Status      string   `json:"status"`            // "Delivered", "Arriving May 20", "Out for delivery"
	ETADate     string   `json:"etaDate,omitempty"` // ISO YYYY-MM-DD
	DeliveredOn string   `json:"deliveredOn,omitempty"`
	TrackURL    string   `json:"trackUrl,omitempty"`
	ItemTitles  []string `json:"itemTitles,omitempty"`
}

// OrderDetail is the parsed order-details page.
type OrderDetail struct {
	OrderID       string            `json:"orderId"`
	PlacedDate    string            `json:"placedDate,omitempty"`
	PlacedRaw     string            `json:"placedDateRaw,omitempty"`
	ShipTo        string            `json:"shipTo,omitempty"`
	PaymentMethod string            `json:"paymentMethod,omitempty"`
	PaymentLast4  string            `json:"paymentLast4,omitempty"`
	Items         []OrderItem       `json:"items,omitempty"`
	Shipments     []ShipmentSummary `json:"shipments,omitempty"`
	ItemSubtotal  float64           `json:"itemSubtotal,omitempty"`
	Shipping      float64           `json:"shipping,omitempty"`
	TaxAmount     float64           `json:"tax,omitempty"`
	GrandTotal    float64           `json:"grandTotal,omitempty"`
	Currency      string            `json:"currency,omitempty"`
}

// ParseOrderDetail walks an order-details HTML page and returns a structured
// OrderDetail. Fields not present in the input are left zero / empty. baseURL is
// the configured marketplace origin used to resolve relative product/track
// links; pass "" to default to the US storefront.
func ParseOrderDetail(htmlBytes []byte, baseURL, orderID string) (*OrderDetail, error) {
	doc, err := Parse(htmlBytes)
	if err != nil {
		return nil, err
	}
	od := &OrderDetail{Currency: CurrencyForBaseURL(baseURL)}

	// Parse against rendered text only. Amazon's order pages embed the session
	// token (ue_sid) and JSON config blobs inside <script>; a whole-document
	// Text() walk pulls those order-ID-shaped strings into the stream and
	// hijacks every selector (the session id 143-… outranking the real order).
	docText := VisibleText(doc)

	// Order ID is authoritative from the request — never a blind page-wide
	// regex. Fall back to the orderId data-component, then visible text.
	od.OrderID = strings.TrimSpace(orderID)
	if od.OrderID == "" {
		if n := FindByDataComponent(doc, "orderId"); n != nil {
			od.OrderID = ExtractOrderID(VisibleText(n))
		}
	}
	if od.OrderID == "" {
		od.OrderID = ExtractOrderID(docText)
	}

	// Placed date: data-component="orderDate" holds e.g. "May 12, 2026".
	if n := FindByDataComponent(doc, "orderDate"); n != nil {
		if raw := FirstDateLike(VisibleText(n)); raw != "" {
			od.PlacedRaw = raw
			if t := ParseDate(raw); !t.IsZero() {
				od.PlacedDate = t.Format("2006-01-02")
			}
		}
	}
	if od.PlacedDate == "" {
		if i := strings.Index(strings.ToUpper(docText), "ORDER PLACED"); i >= 0 {
			window := docText[i:min(i+60, len(docText))]
			raw := FirstDateLike(window)
			if raw != "" {
				od.PlacedRaw = raw
				if t := ParseDate(raw); !t.IsZero() {
					od.PlacedDate = t.Format("2006-01-02")
				}
			}
		}
	}

	// Ship-to: text after "Ship to" up to the next "Payment method" or "Order"
	if i := strings.Index(docText, "Ship to"); i >= 0 {
		window := docText[i+len("Ship to"):]
		end := len(window)
		for _, marker := range []string{"Payment method", "Change shipping address", "Order #"} {
			if j := strings.Index(window, marker); j > 0 && j < end {
				end = j
			}
		}
		od.ShipTo = strings.TrimSpace(window[:end])
	}

	// Payment method + last 4.
	if i := strings.Index(docText, "Payment method"); i >= 0 {
		window := docText[i+len("Payment method") : min(i+200, len(docText))]
		// First fragment until next section keyword.
		end := len(window)
		for _, marker := range []string{"Earns", "Order Summary", "Item(s) Subtotal", "Shipping & Handling"} {
			if j := strings.Index(window, marker); j > 0 && j < end {
				end = j
			}
		}
		pm := strings.TrimSpace(window[:end])
		// "Prime Visaending in 1234" -> "Prime Visa" + "1234"
		if last4 := ExtractLast4(pm); last4 != "" {
			od.PaymentLast4 = last4
			pm = strings.TrimSpace(strings.SplitN(pm, "ending in", 2)[0])
			pm = strings.TrimSpace(strings.SplitN(pm, "ending", 2)[0])
		}
		od.PaymentMethod = pm
	}

	// Money totals: labels are immediately followed by the amount in visible
	// text ("Grand Total: $19.98"). Marketplace tax labels vary (US "Sales
	// Tax"/"Estimated tax", CA "GST/HST", etc.).
	od.ItemSubtotal = moneyAfter(docText, "Item(s) Subtotal")
	if od.ItemSubtotal == 0 {
		od.ItemSubtotal = moneyAfter(docText, "Subtotal")
	}
	od.Shipping = moneyAfter(docText, "Shipping & Handling")
	for _, lbl := range []string{"Estimated tax to be collected", "GST/HST", "Estimated GST/HST", "Sales Tax", "Tax"} {
		if t := moneyAfter(docText, lbl); t != 0 {
			od.TaxAmount = t
			break
		}
	}
	// Grand total label varies: physical orders use "Grand Total", digital
	// (D01) orders use "Total for this Order", some variants "Order Total".
	for _, lbl := range []string{"Grand Total", "Total for this Order", "Order Total"} {
		if v := moneyAfter(docText, lbl); v != 0 {
			od.GrandTotal = v
			break
		}
	}

	// Items: scope to data-component="itemTitle" regions so footer / promo
	// /dp/ links (e.g. the Amazon credit-card nav) are never mistaken for line
	// items. Each region wraps the product link and title text.
	// Walk the document in order, pairing each item's data-component="itemTitle"
	// with the data-component="unitPrice"/"quantity" that follow it (Amazon
	// renders them as siblings within a purchasedItems row). Indexing into
	// od.Items keeps the association stable across slice growth; scoping to the
	// item components excludes footer/promo /dp/ links.
	itemSeen := map[string]bool{}
	currentIdx := -1
	Walk(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		switch Attr(n, "data-component") {
		case "itemTitle":
			href := firstProductHref(n)
			title := strings.TrimSpace(VisibleText(n))
			asin := ExtractASIN(href)
			key := asin
			if key == "" {
				key = title
			}
			if title == "" || itemSeen[key] {
				currentIdx = -1
				return true
			}
			itemSeen[key] = true
			item := OrderItem{ASIN: asin, Title: title}
			if href != "" {
				item.ProductURL = abs(baseURL, href)
			}
			od.Items = append(od.Items, item)
			currentIdx = len(od.Items) - 1
		case "unitPrice":
			if currentIdx >= 0 && od.Items[currentIdx].UnitPrice == 0 {
				od.Items[currentIdx].UnitPrice = ExtractMoney(VisibleText(n))
			}
		case "quantity":
			if currentIdx >= 0 && od.Items[currentIdx].Quantity == 0 {
				od.Items[currentIdx].Quantity = firstInt(VisibleText(n))
			}
		}
		return true
	})

	// Shipments / status: data-component="shipmentStatus" carries the per-parcel
	// state ("Delivered", "Arriving May 20"). Fall back to legacy class-based
	// shipment blocks when the component is absent.
	for _, sc := range FindAllByDataComponent(doc, "shipmentStatus") {
		st, eta, del := extractStatus(VisibleText(sc))
		if st == "" {
			continue
		}
		if !hasShipment(od.Shipments, st, eta, del) {
			od.Shipments = append(od.Shipments, ShipmentSummary{Status: st, ETADate: eta, DeliveredOn: del})
		}
	}
	if len(od.Shipments) == 0 {
		shipmentBlocks := FindAll(doc, func(n *html.Node) bool {
			return n.Type == html.ElementNode && (HasClassContaining(n, "shipment") || HasClassContaining(n, "shipment-tracking"))
		})
		for _, sb := range shipmentBlocks {
			st, eta, del := extractStatus(VisibleText(sb))
			if st == "" || hasShipment(od.Shipments, st, eta, del) {
				continue
			}
			ship := ShipmentSummary{Status: st, ETADate: eta, DeliveredOn: del}
			Walk(sb, func(n *html.Node) bool {
				if ship.TrackURL != "" {
					return false
				}
				if n.Type == html.ElementNode && n.Data == "a" && strings.Contains(Attr(n, "href"), "ship-track") {
					ship.TrackURL = abs(baseURL, Attr(n, "href"))
					return false
				}
				return true
			})
			od.Shipments = append(od.Shipments, ship)
		}
	}

	// Cancelled orders render a near-empty page (no shipmentStatus component, no
	// orderDate, no totals). When nothing else was found, label the order
	// Cancelled so a dump explains the empty row instead of looking like a parse
	// failure. Scoped to the no-shipment case to avoid matching a "Cancelled
	// orders" nav link on a normal order page.
	if len(od.Shipments) == 0 {
		lower := strings.ToLower(docText)
		if strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled") {
			od.Shipments = append(od.Shipments, ShipmentSummary{Status: "Cancelled"})
		}
	}

	return od, nil
}

// firstProductHref returns the first /dp/ or /gp/product/ link href within n.
func firstProductHref(n *html.Node) string {
	var href string
	Walk(n, func(x *html.Node) bool {
		if href != "" {
			return false
		}
		if x.Type == html.ElementNode && x.Data == "a" {
			if h := Attr(x, "href"); strings.Contains(h, "/dp/") || strings.Contains(h, "/gp/product/") {
				href = h
				return false
			}
		}
		return true
	})
	return href
}

// firstInt returns the first run of digits in s as an int, or 0.
func firstInt(s string) int {
	start := -1
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			break
		}
	}
	if start < 0 {
		return 0
	}
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n := 0
	for _, c := range s[start:end] {
		n = n*10 + int(c-'0')
	}
	return n
}

// hasShipment reports whether a shipment with the same status/eta/delivered is
// already recorded, so the component and class-based passes don't double-count.
func hasShipment(shipments []ShipmentSummary, status, eta, delivered string) bool {
	for _, s := range shipments {
		if s.Status == status && s.ETADate == eta && s.DeliveredOn == delivered {
			return true
		}
	}
	return false
}

// moneyAfter returns the first money value appearing after label in text.
//
// On current Amazon order-summary markup the label and its amount sit in
// adjacent layout columns, so VisibleText emits a run of whitespace between
// them ("Grand Total:" … "$19.98"). The window is sized to span that gap; the
// amount is always the first money token after its own label, so a generous
// window cannot bleed into the next row's value.
func moneyAfter(text, label string) float64 {
	i := strings.Index(text, label)
	if i < 0 {
		return 0
	}
	window := text[i:min(i+len(label)+300, len(text))]
	return ExtractMoney(window)
}
