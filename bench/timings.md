# Per-command timings

Set `TUNA_STATS=1` on the instrumented `tuna_test` executable. Its final stderr
line contains the arena counters, the fault counters and a `timings_ns` object.
The benchmark keeps the entire object in each instrumented sample under
`arena[].stats[build].timings_ns`. These measurements belong to a separate
invocation from the production latency samples. The production executable
contains no timing probes or environment switch for this report.

Values are elapsed wall time in nanoseconds, including scheduling delays and
instrumentation overhead. Linux and macOS use `CLOCK_MONOTONIC`. Windows uses
`QueryPerformanceCounter` scaled by `QueryPerformanceFrequency` with integer
truncation to nanoseconds. Clock resolution varies. A zero can mean that a
stage was skipped or that both samples fell on one clock tick. A failed clock
read, a backwards reading or an unrepresentable duration yields JSON `null`
for that measurement and any sum that includes it.

## Intervals

| Field | Start and end |
| --- | --- |
| `lock_wait` | From entry into sentinel acquisition through opening, verifying and attempting the exclusive lock, including sleeps and retries. Stops on success before debug metadata and the test hold, or on acquisition failure or timeout. This measures acquisition latency, including the uncontended case. |
| `read` | Tasks loading, including path setup, preflight, opening, input allocation, reads and input close. Excludes the entire sentinel acquisition call, including debug metadata and the test hold. For validation it also includes opening, scanning, checking and closing the specification header and collecting header diagnostics. |
| `parse` | The plan parser call, including JSON decoding and creation of the plan representation. |
| `structural` | The structural validation call, including graph preparation and diagnostics. |
| `state` | The state transition call for start or record. UTC timestamp retrieval happens before this interval. |
| `query` | The next or status query call. Includes building the data object in the response writer and any writes triggered as its buffer fills. Excludes later writes of still-buffered bytes. |
| `response` | Emission of the entire command envelope, including the query when applicable, stdout writes and the final flush. |
| `plan_stream` | Initialization of the temporary-file writer through the final flush of the formatted plan. Includes all temporary-file write calls. |
| `persistence` | The entire atomic store call, including creating the temporary file, streaming the plan, applying permissions, syncing, closing, replacing, directory synchronization where supported, retries and cleanup on handled failures. A transition that leaves the file unchanged skips this interval. |

## Sums and overlap

- `processing = parse + structural + state + query`.
- `serialization = response + plan_stream`.

The query runs inside response emission. Plan streaming runs inside persistence.
Consequently, `query` belongs to both processing and serialization, and
`plan_stream` belongs to both serialization and persistence. The writer streams
directly to the OS, so the serialization intervals include time waiting for I/O.
They cannot isolate pure encoding cost.

For a subtotal with each measured interval counted once, use
`lock_wait + read + processing + serialization + persistence - query - plan_stream`.
This omits process startup, argument decoding and parsing, sentinel metadata,
the test hold, ordinary transaction teardown, diagnostic printing, statistics
reporting and arena destruction. Use the external benchmark for end-to-end
latency. Handled errors include the intervals reached before failure. Forced
process termination can prevent the final report.
