# Explore a trace in the browser

Open [the local demo](../README.md#quick-start) at
[127.0.0.1:8081](http://127.0.0.1:8081/). For your own instance,
[enable the UI](configuration.md#run-with-an-existing-backend) and restart.
The UI and its read endpoints share a dedicated port. Keep it private.
No assistant or MCP connection is required.

## Find a request

Paste a 32-digit hexadecimal **Trace ID** and choose **Открыть** to go
straight to a trace. If you have no ID, choose a service and a time
window from 15 minutes to 30 days. All search filters are visible
on the main page, including on mobile. You can type a service name.

Use **Ещё сервисы** or **Ещё операции** to load another page of names.
Open **Операция** and type part of a name to narrow the list. Select the
exact operation or **Все операции** to clear the filter. Changing the service
also clears the operation. If the list is incomplete or unavailable, use
**Ввести операцию вручную** to enter an exact name. Optionally select
**Только ERROR**, then choose **Найти**.

The first search uses the first discovered service and the last hour.
The list shows up to 100 candidates. Select a root operation to open the
full trace waterfall with no span selected. The root service can differ
from the service that matched. If a new trace is missing, retry after
indexing or open it by ID. See [search behavior and backend limits](backends.md#understand-search-results).

## Inspect a span

Select a row to inspect that span. On a narrow screen, its details fill
the view. Choose **Спаны** to return to the full-width waterfall.
A direct span link opens its details immediately. If the span is missing,
the waterfall stays visible with a warning.

**Диагностика** keeps spans with error evidence and their recorded
ancestors. The counter includes only explicit OpenTelemetry ERROR statuses.
An HTTP 500, RPC failure or exception can appear as evidence even with a
different status.

- **Спан** groups fields by operation, including HTTP, database, RPC,
  messaging, GenAI and tool calls. **Ресурс** describes the emitting service,
  its runtime and host. Instrumentation scope is shown separately.
- Select **Ключи** to the right of the tabs to show the original keys
  within each group. Search by label, key or displayed value. Unmapped fields appear
  under **Прочие атрибуты**. Legacy and current keys remain distinct.
- **События** and **Связи** appear when data is present. Follow a link to
  the referenced trace and span. The copy button beside the span timing
  copies a direct link to the current selection.
- The filter icon beside a string, numeric or boolean value searches the same service
  and time window with that exact span or resource attribute. It clears
  the operation and ERROR filter. Backend restrictions still apply.

## Understand missing data

The UI distinguishes a partial source read from omitted details. It reads
at most 10,000 spans in a trace. The source trace and the browser response
must each fit within 16 MiB. An oversized trace fails as a whole. The inspector
shows all returned attributes, events and links. A warning indicates values
dropped before Trace Explorer received the trace.

The browser shows string, numeric and boolean attributes by default,
including custom keys. For example, **Сеть** and **ID сети** show the
recorded Swarm network name and ID. A value can be visible even when
the backend cannot accept its key or value in a search filter.

[Recorded values](compression.md#attribute-values) can include SQL,
headers, nested objects and binary data regardless of **Ключи**. Keep secrets
out of telemetry and share trace links only with authorized readers.
