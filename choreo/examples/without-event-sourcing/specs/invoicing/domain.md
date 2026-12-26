# Invoicing Domain

Behavioral rules for the state-based Invoicing bounded context (`specs/invoicing/invoicing.choreo`).

## Aggregate Rules (`Invoice`)

1. An invoice starts unissued (`Status == ""`) and transitions to `DRAFT` when `IssueInvoice` emits `InvoiceIssued`.
2. `IssueInvoice` rejects already-issued invoices (`ErrAlreadyIssued`), blank `customer_id` (`ErrEmptyCustomerID`), blank `customer_email` (`ErrEmptyCustomerEmail`), blank `tax_id` (`ErrEmptyTaxID`), and non-positive `total_cents` (`ErrInvalidAmount`).
3. `InvoiceIssued` encrypts `customer_email` with an erasable per-invoice key (`@encrypt(erasable)`) and `tax_id` with a rotatable customer-scoped key (`@encrypt(rotatable, by: customer_id)`).
4. `SendInvoice` is permitted only while an invoice is in `DRAFT`; it rejects missing invoices (`ErrNotFound`) and non-draft invoices (`ErrNotDraft`), transitioning to `SENT` and emitting `InvoiceSent`.
5. `RecordSettlement` is permitted only while an invoice is in `SENT`; it rejects un-sent or already-settled invoices (`ErrNotSent`, `ErrAlreadySettled`). A `"paid"` settlement emits `InvoicePaid` and transitions to `PAID`; any other settlement status emits `InvoiceFailed` with the failure reason and transitions to `FAILED`.
6. `VoidInvoice` rejects missing invoices (`ErrNotFound`) and paid invoices (`ErrAlreadyPaid`). Voiding an already-voided invoice is an idempotent no-op that emits zero events. Voiding a `DRAFT`, `SENT`, or `FAILED` invoice transitions to `VOIDED` and emits `InvoiceVoided`.

## Policies & External Systems

1. `BillingPolicy` reacts to `InvoiceSent` by unconditionally calling `PaymentGateway` via `"PaymentGateway Outbound ACL"` to request payment collection.
2. When `total_cents >= 100000`, `BillingPolicy` also evaluates the `"high value invoice"` guard and calls `EmailNotifier` via `"EmailNotifier Outbound ACL"`.
3. `PaymentGateway` delivers asynchronous settlement webhooks authenticated by HMAC-SHA256 signature verification at the HTTP delivery edge before translating the payload via `"PaymentGateway Inbound ACL"` and dispatching `RecordSettlement`.
4. Outbound HTTP status codes `>= 400` are translated into errors inside the production gateway adapters and surface as rejected external calls in choreography traces.

## Read Model Freshness (`invoice_summaries`)

1. `invoice_summaries` is maintained **inline** inside the `Invoice` PostgreSQL write transaction alongside the state row and outbox event record (read-your-writes consistency).
2. `GetInvoiceSummary` reads `invoicing.invoice_summaries` and formats `display_total` from `total_cents`.
