# Changelog

The Go SDK and worker use independent semantic versions. Supplier compatibility
is recorded separately in `TQCenterVersion` and `TQCenterSHA256`.

## v1.0.17 - 2026-09-05

Compatible with the unchanged `tqcenter.py 1.0.16` snapshot and TongDaXin V7.73.
There is no tqcenter 1.0.17 snapshot in this release.

- Preserve batch formula results when `TdxFuncMain` returns instrument objects
  beside `ErrorId`; continue supporting results wrapped in `Value`.
- Exclude envelope fields, including `Value: null`, from flattened results and
  preserve numeric strings and nested values without conversion.
- Return `VendorError` for batch `ErrorId=19`, even when partial data is present;
  callers must handle the error instead of accepting an incomplete result.
- Decouple SDK/worker versioning from supplier compatibility in documentation,
  tests, worker version checks, snapshot paths, and release manifests. Packaging
  now requires an explicit `-TQCenterVersion` argument.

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
