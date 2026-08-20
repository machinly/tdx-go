# Changelog

The tdx-go release version follows the translated `tqcenter.py` version.

## v1.0.16 - 2026-08-20

Validated with `tqcenter.py 1.0.16`, TongDaXin V7.73, and the current local
`TPythClient.dll`.

- Translates all 73 public `tqcenter` interfaces into typed Go APIs without a
  Python runtime or Python subprocess.
- Adds a process-isolated concurrent connection pool with four workers by
  default, bounded admission, session affinity, crash isolation, and automatic
  worker recovery.
- Covers every DLL interface with contract tests for successful responses,
  vendor errors, malformed JSON, null responses, cancellation, timeout, and
  concurrent calls.
- Adds opt-in real-DLL integration coverage for read-only APIs, formula
  sessions, subscriptions, worker recovery, redacted account reads, and
  reversible client actions.
- Keeps client writes, account access, trading, and source transfer behind
  explicit safety controls. Real trading and real source transfer are never
  exercised by the test suite.
- Preserves the exact supplier wrapper snapshot at
  `reference/tqcenter/1.0.16/tqcenter.py`.

Known supplier boundaries:

- `tqcenter.py` does not expose an L2 API, so this release does not add one.
- Historical minute data, some professional-data fields, and the trading
  calendar remain subject to the limitations of the local TDX data and
  authorization state.
- `TPythClient.dll` is proprietary and is not included in release archives.
