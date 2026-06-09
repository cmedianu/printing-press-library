# amazon-orders CLI — TODO / handoff

Context: this CLI was extended to work against **amazon.ca** (Canadian marketplace) and to
read Amazon's current Siege-client-side-encrypted order pages. Branch:
`fix/amazon-orders-markup-ca-curl`. Nothing has been pushed. Local store lives at
`~/.local/share/amazon-orders-pp-cli/data.db` (generic `resources` table, JSON payloads).

## Status (working)

- Auth to amazon.ca via DevTools **Copy as cURL** → `auth import --stdin --curl < /tmp/x`
  (cookie domain `.amazon.ca`, marketplace pinned). The Go client needs a **fresh
  `aws-waf-token`**; sessions rotate fast (amazon.ca forces `openid.pape.max_auth_age=0` on
  the orders page) — re-import a fresh cURL when commands start returning 0/401.
- `orders list` / `orders list --enrich` / `orders get <id>` work; currency = CAD.
- `sync --full --years 2` walks 2 calendar years, enriches each order from its
  invoice/detail page, and persists full per-order rows: `total`, `placedDate`, `currency`,
  `paymentMethod`/`paymentLast4`, `shipTo`, `itemSubtotal`, `tax`, `shipping`, line `items[]`
  (title, asin, unitPrice, productUrl), `detailUrl`/`invoiceUrl`.
- `spend --by year/month` aggregates correctly across all synced years.

Last verified store: 218 orders (2025: 152 / $4,459.96; 2026: 59 / $3,046.32).

---

## Open item 1 — Transactions sync — ✅ DONE

The parser (`internal/parser/transactions.go`) already worked correctly (signed amount, date,
paymentLast4, orderId, description — the earlier "only orderId" was an `--agent`/`--compact`
artifact). The only bug was that `sync` stored the page as raw HTML. Fixed by:

- `internal/client/client.go` — `do()` now sends a `url.Values` body as
  `application/x-www-form-urlencoded` (Amazon's ppw widget endpoints need it).
- `internal/cli/sync.go` — added `syncTransactionsResource` + dispatch branch: parses each
  page, upserts structured rows keyed by `date|orderId|amount|last4|descSlug` (idempotent),
  and walks the **POST-based pagination** (CSRF token from escaped JSON in `ppw-widgetState`,
  `DefaultNextPageNavigationEvent` next-key field, capped at `--max-pages`).

Verified: synced **985 transactions** spanning **2020-06 → 2026-06** (851 charges −$31,215.46,
134 refunds +$7,112.82); 984/985 carry orderId, 925/985 carry last-4. Store has 0 raw rows.

Note: transactions pagination has no year cap (it walked the full 6-yr ledger); `--max-pages`
(default 100) bounds it. `returns` (`internal/cli/returns.go`) should now work since
transactions carry amounts — worth a verify pass.

**Matching recipe now available:** Simplifi txn ⇄ Amazon transaction on `amount + date +
paymentLast4`; `transaction.orderId` ⇄ `order.items[]` for the note text; refunds = positive
amounts. (Orders only cover 2 yrs / 218, so transactions older than that have no synced order
for item detail — bump `sync --years` if deeper order detail is needed.)

## Open item 2 — `shipments` / `status` coverage only 38/218 (MEDIUM)

`fetchOrderEnrichment` (`internal/cli/orders_list.go`) tries `/gp/css/summary/print.html`
(invoice) FIRST and returns as soon as it has total||date. The invoice page has financials
but **no shipment/status**; only `/your-orders/order-details` carries those. So shipments +
status only land for the 38 orders where the invoice yielded nothing.

**Fix:** merge both pages — use invoice for money, then also fetch order-details to fill
`shipments`/`status` when empty. Cost: ~2 requests/order (~doubles the 2-yr sync to ~12-14
min). Alternatively fetch order-details first and only fall back to invoice for the total.

## Open item 3 — sync degrades enriched rows on bot-wall (HIGH, data-loss bug)

Confirmed the hard way: a deep `sync --full --years 7` tripped Amazon's bot wall partway
(23-min walk), and **`syncOrdersResource` then upserted BARE order rows (id only, enrichment
failed → empty) OVER previously-enriched rows** — it dropped 2025 from 152 enriched to 86. So
a re-sync that hits the wall *destroys* good local data.

**Fix options:**
- In `syncOrdersResource`, **don't upsert an order whose enrichment came back empty if a richer
  row already exists** in the store (read-before-write, or merge: keep existing items/total/date
  when the fresh fetch has none).
- Detect the wall (a run of consecutive empty enrichments / a challenge page) and **abort the
  walk** rather than persisting bare rows.
- Cap/space enrichment: `sync` should pace at ~1 req/s and/or bound depth per run; deep walks
  reliably trip the wall. Consider a `--year YYYY` single-year sync (vs only cumulative
  `--years N`) so backfill can go one gentle year at a time without re-walking newer years.

Workaround in use: enrich one year at a time via `orders list --time-filter year-YYYY --enrich`
paged at `--rate-limit 1`, keep only rows with items, upsert directly into the store
(`~/amazon-enrich/enrich_year_to_store.py`).

## Open item 4 — minor

- Item-level `seller` / `condition`: present in the `OrderItem` struct but
  `ParseOrderDetail` (`internal/parser/order_detail.go`, item loop ~line 180) never sets them
  → always empty. Add "Sold by …" / "Condition: …" extraction if wanted.
- `paymentLast4` populated on only 42/218 (vs `paymentMethod` 211/218) — last-4 extraction
  from the payment string is inconsistent. Not blocking (it's effectively all one card,
  Mastercard ••7343), but worth tightening for robust card matching.

---

## Handoff / build-test-resync loop

```bash
cd /home/calin/work/printing-press-library/library/commerce/amazon-orders
# edit, then:
go build ./... && go vet ./internal/...
# reinstall (binary symlinked at ~/bin/amazon-orders-pp-cli -> ./bin/...)

# refresh session (cookie rotates): paste DevTools "Copy as cURL" into /tmp/x, then:
amazon-orders-pp-cli auth import --stdin --curl < /tmp/x

# resync 2 years:
amazon-orders-pp-cli sync --full --years 2 --agent
```

**Offline parser testing without burning the session / hitting Amazon:** save a real page
(`/tmp/ca_orders.html`, `/tmp/live_now.html`) and serve it locally, then point the CLI at it:

```bash
python3 -c "import http.server,socketserver;h=open('/tmp/live_now.html','rb').read();\
H=type('H',(http.server.BaseHTTPRequestHandler,),{'do_GET':lambda s:(s.send_response(200),\
s.send_header('Content-Length',str(len(h))),s.end_headers(),s.wfile.write(h)),'log_message':lambda *a:None});\
socketserver.TCPServer(('127.0.0.1',8801),H).serve_forever()" &
AMAZON_ORDERS_BASE_URL=http://127.0.0.1:8801 amazon-orders-pp-cli orders list --data-source live --agent
```

For the transactions parser, capture a live transactions page the same way my orders debug did
(Python urllib with the cookie from `~/.config/amazon-orders-pp-cli/config.toml` `access_token`,
UA = the Mac Chrome string the CLI uses), save it, and iterate the parser against the file.

Do **not** push — keep changes local on `fix/amazon-orders-markup-ca-curl`.
