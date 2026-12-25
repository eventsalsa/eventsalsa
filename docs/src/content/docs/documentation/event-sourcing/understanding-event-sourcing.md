---
title: Understanding event sourcing
description: A plain-English, example-driven guide to event sourcing—follow one order from placement to refund and learn how every piece fits together.
---

Imagine tracking a bank account on a whiteboard. Every time money comes in or goes out, you erase the old balance and write the new one. You always know what is in the account right now, but the moment you wipe the board, the story of how you got there is gone.

A bank statement works differently. Nothing gets erased—every deposit, purchase, fee, and refund is added as a new line in order, and your current balance is simply the result of adding them up.

**Event sourcing** brings that bank-statement idea to your software. Instead of overwriting a database row every time something changes, you save each meaningful thing that happened, in order, as an event.

## One order, two ways to remember it

Suppose customer `cust_42` buys a coffee grinder from your online store. A few days later, the order ends up refunded.

In a typical CRUD database, your `orders` table keeps a single row and overwrites it along the way:

| id | customer | status | total |
| --- | --- | --- | --- |
| `ord_123` | `cust_42` | `refunded` | `€129.00` |

That row answers *"what is the status right now?"*—and nothing else. The first time a teammate or support agent opens the ticket, they hit dead ends:

- Why was it refunded?
- Did the customer originally order anything else and remove it before paying?
- Did their card fail first?
- Was a discount applied?

Every answer was erased the moment the row was updated.

Now look at the exact same order, `ord_123`, stored as an ordered timeline of what actually happened:

| # | Event | Details |
| --- | --- | --- |
| 1 | `OrderPlaced` | customer `cust_42`, currency EUR |
| 2 | `ItemAdded` | coffee grinder, 1 × €129 |
| 3 | `ItemAdded` | espresso cups, 2 × €34 |
| 4 | `ItemRemoved` | espresso cups |
| 5 | `OrderConfirmed` | total €129 |
| 6 | `PaymentDeclined` | insufficient funds |
| 7 | `PaymentCaptured` | €129 |
| 8 | `OrderRefunded` | €129, damaged in transit |

Nothing was overwritten. Each event is a short, past-tense record of something that already happened, and every question support asked now has a direct answer right in the order's history.

This ordered history for a single object—here, everything belonging to `ord_123`—is called a **stream**. The number beside each event (`1` through `8`) is its version inside that stream.

## How do we know the order's current state?

If the database stores a list of events instead of a single row, how does the app know what `ord_123` looks like right now?

It walks through the events in order and updates a tiny in-memory summary at each step—just like tallying a bank statement from top to bottom. Replaying events `1 → 7` for `ord_123` gives:

```text
1. OrderPlaced       → status: draft,     items: [],                           total: €0
2. ItemAdded         → status: draft,     items: [coffee grinder],             total: €129
3. ItemAdded         → status: draft,     items: [coffee grinder, cups ×2],    total: €197
4. ItemRemoved       → status: draft,     items: [coffee grinder],             total: €129
5. OrderConfirmed    → status: confirmed, items: [coffee grinder],             total: €129
6. PaymentDeclined   → status: confirmed, items: [coffee grinder],             total: €129
7. PaymentCaptured   → status: paid,      items: [coffee grinder],             total: €129
```

At event 7, `ord_123` is **paid**, contains **one coffee grinder**, and totals **€129**.

Now suppose a support agent clicks **Refund `ord_123`** because the box arrived damaged. The app handles that request in three steps:

1. Replay events `1 → 7` to see the current state (`status: paid`, not yet refunded).
2. Check the business rule: *"Can this order be refunded?"* Yes—it is paid and has not been refunded yet.
3. Save a new event, **#8 `OrderRefunded`** (€129, damaged in transit), to the end of the stream.

If someone accidentally clicks **Refund `ord_123`** a second time, the exact same steps run again—except now replaying events `1 → 8` produces `status: refunded`. The rule says no, the request is rejected, and no duplicate refund is saved.

That entire write loop fits on two lines:

```text
Replay events (1 → n)  →  current state
Command + current state → check rules → append new event(s) (or reject)
```

Notice how clean that is to test: given a short list of past events and a command, your business rules return either the new events or an error—no database needed.

## What if two requests hit the same order at the same time?

Picture `ord_123` sitting at **version 7** (`status: paid`). Two people act at the exact same moment—one clicks **Refund**, the other clicks **Ship** (or two browser tabs click **Refund** twice):

- Both requests read events `1 → 7` and see a paid order at version 7.
- Both decide their action is valid.
- Both try to save their new event as **version 8**.

When saving, the event store checks one simple question: *"Is `ord_123` still at version 7?"*

- The **first** request arrives, sees version 7, and saves version 8 (`OrderRefunded`).
- A millisecond later, the **second** request arrives expecting version 7, sees version 8 instead, and is rejected cleanly.

Instead of silently overwriting the first decision, the second request can reload the fresh state (`status: refunded`) and respond accurately. This check is called **optimistic concurrency**: you assume collisions are rare, proceed without locking the whole database, and let the version number catch the rare tie.

## How do I list all orders or search by customer?

You do **not** replay every order stream in the database just to render an orders page. That would be far too slow.

Instead, a **projection** listens to events as they are written and keeps a normal, query-friendly table up to date—for example, an `order_summaries` table with one row per order:

| order_id | customer | status | total |
| --- | --- | --- | --- |
| `ord_123` | `cust_42` | `refunded` | `€129.00` |

Your UI queries that table the same way it would in any web app—fast indexes, filters, sorting, and pagination. The difference is that `order_summaries` is a **read model**, not the source of truth: the event stream is.

### The payoff six months later

Imagine Product walks over half a year after launch and asks: *"How often do shoppers remove items from their cart before checking out?"*

With CRUD, that data vanished the moment `espresso cups` was deleted from the row. With event sourcing, `ItemRemoved` (event 4 on `ord_123`) is still sitting in the log. You write a brand-new projection, replay past events through it, and answer the question retroactively—without having predicted it on day one.

Because read models are independent, the exact same stream of events can feed as many views as you need:

- a customer-facing order list
- a finance refund report
- a cart-drop analytics dashboard

### Inline vs. async projections

You generally update a read model in one of two ways:

- **Inline:** updated inside the same database transaction as the new event. The moment a write succeeds, the table already reflects it. Great for a small lookup table that a user reads immediately after saving.
- **Async:** updated in the background by a separate worker catching up on new events. It stays out of the way of writes and scales cleanly across many read models, at the cost of a brief delay (usually milliseconds) before the view catches up.

## What about things that happen *because* of an event?

Events do more than build tables—they also connect steps of a workflow.

Look back at `ord_123`:

- When **`OrderConfirmed`** happens, the billing service charges the customer's card.
- When **`PaymentCaptured`** happens, fulfillment schedules shipping and emails a receipt.
- When **`OrderRefunded`** happens, finance updates its ledger and notifies the customer.

Handlers that listen for an event and trigger the next step are called **reactions** (or **policies**). They keep each part of your system focused on one job instead of cramming cart validation, billing, shipping, and email into one giant checkout function.

## The three real-world worries

Every developer encountering event sourcing asks the same three practical questions. Here are the straightforward answers.

### 1. Won't replaying long histories get slow?

Most streams—like an order—only ever have a handful of events. Replaying eight events takes practically zero time.

For the few streams that grow huge (say, a busy ledger account with 50,000 entries), you use a **snapshot**. Think of it as a bookmark: you save the folded state at event 5,000. Next time you load that stream, you start from the bookmark and replay only events `5,001+`. Because the events remain the real source of truth, a snapshot is completely disposable—if you delete it, you simply rebuild the state from the beginning.

### 2. What if event fields change over time?

You never go back and edit old events in place. History stays untouched.

Instead, you keep the `v1` shape as-is, start writing new events as `v2`, and translate `v1 → v2` in memory whenever you read an older stream. Your business rules only ever have to think about the latest shape, while old histories remain valid forever.

### 3. What about GDPR and the "right to be forgotten"?

If you cannot delete historical events, how do you erase someone's personal data?

A common pattern is **crypto-shredding**. You encrypt personal fields (like an email address or shipping address) using an encryption key dedicated to that customer. When they ask to be forgotten, you delete their key. The order events stay intact so accounting totals still add up, while the personal details inside them become permanently unreadable.

:::tip[Plan personal data up front]
Decide which fields hold personal data before your first production release. It is much easier to encrypt them from event one than to scrub plaintext out of an existing history later.
:::

## When to use event sourcing—and when not to

Event sourcing is a tool, not a rule for every table in your database.

**Reach for it when history matters:**

- orders, payments, refunds, and financial ledgers
- inventory movements and multi-step approval workflows
- domains where audit trails, explaining *"why did this happen?"*, or building new views later provide real value

**Stick with a plain CRUD table when it does not:**

- app settings, user preferences, and simple profile fields
- reference lists and lookup catalogs where only the latest value matters

You can happily mix both in the same application—use events for the core lifecycle of an order, and a plain relational table for your store's settings.

## How `eventsalsa` maps to these ideas

Each module in `eventsalsa` handles one piece of the picture so you can adopt only what you need:

| Concept from this guide | Module | What it does |
| --- | --- | --- |
| Event streams & version checks | [Store](../../components/store/) | Stores ordered event streams in PostgreSQL and enforces optimistic concurrency |
| Rebuilding state & handling commands | [CQRS](../../components/cqrs/) & [Persistence](../../components/cqrs/persistence/) | Runs commands and wires both event-sourced and plain table repositories |
| Testing rules without a database | [Spectest](../../components/spectest/) | Checks `given events + command → new events` rules in memory |
| Async read models & reactions | [Consumer](../../components/consumer/) | Runs background projections and event-driven reactions with safe checkpoints |
| Bookmarks for long streams | [Snapshot](../../components/snapshot/) | Saves disposable checkpoints so long streams load fast |
| Crypto-shredding & sensitive fields | [Encryption](../../components/encryption/) | Encrypts personal fields with per-customer keys you can destroy on erasure |
| Mapping flows & reactions | [Choreography](../../components/choreo/) | Lets you sketch and verify how commands, events, and reactions connect |
| Schema safety checks | [AI Kit](../../components/kit/) | Guards event schemas and shares architecture rules with coding agents |

## Where to go next

- [Take a tour](../../../tour/) — see the full workflow on a realistic project from start to finish.
- [Getting started](../../getting-started/) — set up your first `eventsalsa` service.
- [Store](../../components/store/) — dive into appending, reading, and versioning event streams.
- [CQRS Persistence](../../components/cqrs/persistence/) — connect your domain rules to event-sourced or state-based storage.
