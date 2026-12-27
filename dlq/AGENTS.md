# Developer Agent Guidelines — eventsalsa/dlq

This module provides a standalone PostgreSQL-backed dead-letter queue decoupled from `store`, `consumer`, `cqrs`, and `watermill`.

## Verification

Run checks from `dlq/`:

```bash
make fmt
make check
```
