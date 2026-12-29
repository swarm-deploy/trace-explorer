# Explore a trace in the browser

Open [the local demo](../README.md#quick-start) at
[127.0.0.1:8081](http://127.0.0.1:8081/). For your own instance,
[enable the UI](configuration.md#run-with-an-existing-backend) and restart.
The UI and its read endpoints share a dedicated port. Keep it private.
No assistant or MCP connection is required.

## Find a request

Paste a 32-digit hexadecimal **Trace ID** and choose **Открыть** to go
straight to a trace. If you have no ID, choose a service and a time
window from 15 minutes to 24 hours. All search filters are visible
on the main page, including on mobile. You can type a name
if discovery is incomplete. Add an exact operation or select **Только ERROR**,
then choose **Найти**.

The first search uses the first discovered service and the last hour.
The list shows up to 100 candidates. The displayed operation belongs to the
root, which can differ from the service that matched. If a new trace is
missing, retry after indexing or open it by ID. See [search behavior and
backend limits](backends.md#understand-search-results).

## Inspect a span

Select a row in the waterfall. On a narrow screen, **Спаны** returns to the
tree. **Диагностика** keeps spans with error evidence and their recorded
ancestors. The counter includes only explicit OpenTelemetry ERROR statuses.
An HTTP 500, RPC failure or exception can appear as evidence even with a
different status. A highlighted span is a starting point for investigation.

- **Спан** groups fields by operation, including HTTP, database, RPC,
  messaging, GenAI and tool calls. **Ресурс** describes the emitting service,
  its runtime and host. Instrumentation scope is shown separately.
- Select **Ключи** to the right of the tabs to show the original keys
  within each group. Search by label, key or displayed value. Unmapped fields appear
  under **Прочие атрибуты**. Legacy and current keys remain distinct.
- **События** and **Связи** appear when data is present. Follow a link to
  the referenced trace and span. The copy button beside the span timing
  copies a direct link to the current selection.
- The filter icon beside an eligible text value searches the same service
  and time window with that exact span or resource attribute. It clears
  the operation and ERROR filter. Backend restrictions still apply.

## Understand missing data

The UI distinguishes a partial source read from omitted details. It reads
at most 10,000 spans in a trace. The source trace and the browser response
must each fit within 16 MiB. An oversized trace fails as a whole. Each
attribute set shows at most 128 entries, with up to 64 events and 64 links
per span. Dropped entries and excluded keys trigger an omission notice.

The browser receives selected diagnostic labels, short names, numeric
values and flags. Sensitive keys such as SQL statements and request headers
are omitted. Unrecognized string values, structured payloads and model
messages are hidden. Free-form error messages can yield a short diagnosis.
**Ключи** does not bypass these limits. Treat the remaining telemetry
and shared links as private.
