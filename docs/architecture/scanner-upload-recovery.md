# Windows scanner upload recovery

The Windows capture process journals each complete frame to `%ProgramData%/FSCM Edge/EdgeRuntime/scanner-ingress` before handing it to the local service. Successful local receipts remove journal entries; explicit rejections retain `.rejected` files for inspection. Transport failures retry with the original capture ID. Keep this directory with the runtime database during upgrades.

Bound order scans no longer require a cached active session. Missing or expired sessions are sent with session ID zero so the center can start/resume work using the binding's configured default operation. Account binding and operation commands still require center connectivity.

The Go service commits capture receipts and outgoing scan events in one SQLite transaction. Capture ID is also the event ID. The center must return an acknowledged event and a nonzero record ID before a scan leaves the outbox as delivered. Missing operation configuration retries with backoff; unrecognized content moves to dead letters. Authorization failures remain retryable. Existing namespace, binding and fingerprint checks remain authoritative.

Local administrator routes:
- `GET /edge/scanners/results/:id`: capture receipt and current delivery outcome (queued, uploaded or failed); queued includes the latest upload error.
- `POST /edge/scanners/events/:id/retry`: expedite an existing failed outbox event; terminal dead letters cannot be replayed here.
- `GET /edge/scanners/status`: pending/dead-letter counts, last failure, center-confirmed device fingerprints.

Registration confirmation is scoped to the last successful device snapshot in this process. Restart requires another center confirmation. Serial acquisition settings and frame delimiters are unchanged because acquisition was confirmed working.

Validation: scanner and registry Go regressions cover no-session scans, duplicate receipts, command handling, business acknowledgements, missing configuration, unrecognized codes and authorization retry. Desktop requires .NET 10. SDK 10.0.404 is now installed in the per-user FscmBuildTools directory. Physical serial acceptance and production rollout remain required. Back up database and journal, deploy both desktop and Go binaries together, validate one node before wider rollout. No center database migration is required.


## Windows package acceptance (2026-11-17)

- .NET SDK 10.0.404 / Windows Desktop runtime 10.0.15 installed under `%LOCALAPPDATA%/FscmBuildTools/dotnet`; use that dotnet.exe explicitly when a machine-wide .NET 8 installation takes precedence.
- Release desktop build succeeded with zero errors. Existing style warnings and a NU1902 advisory for Microsoft.Build.Tasks.Git 10.0.203 remain visible in build output.
- Desktop tests: `dotnet run --project tests/Fscm.Edge.Win.UnitTests/Fscm.Edge.Win.UnitTests.csproj -c Release`: 167 passed, zero failed/skipped. The new journal test verifies offline persistence, process restart and original capture identity.
- Go: `go test ./internal/scanner ./internal/registry -count=1 -timeout=90s` passed. The new HTTP integration test exercises the real client, coordinator and SQLite outbox across missing configuration, restart, retry and duplicate capture.
- Windows backend built with Go 1.25.14 in WSL/Docker, GOOS=windows GOARCH=amd64, version 1.2.8. Desktop and update launcher published win-x64/self-contained. Packaging defaults now include .NET runtime for both executables.
- Inno Setup 6.7.4 downloaded from the publisher's GitHub release API; publisher signature verified and SHA256 matched the release digest. Installer compilation succeeded.
- Output: `artifacts/FSCM-Edge-Setup-1.2.8.exe`, 91,738,710 bytes. SHA256: `c37f14ed54a220094660af3afff5530487b2f70bd1bf3bf0fa7ab4a9805a7dbc`.
- Verified packaged desktop version 1.2.8, bundled Core/Desktop runtimes, update launcher runtime, backend manifest checksum and exclusion of local database files. Default package API/admin credentials are blank.
- `python tests/integration/scanner_upload_smoke.py --binary artifacts/Fscm.Edge.Win/EdgeRuntime/fscm-edge.exe` passed against the actual packaged Windows service and a loopback simulated center: ingress, no-session queue, retained business failure, configuration recovery, center receipt and duplicate idempotency; exactly two upload attempts.
- Smoke results: `artifacts/scanner-upload-smoke.json`; build logs: `artifacts-desktop-build.log`, `artifacts-desktop-tests.log`, `artifacts-publish.log`, `artifacts-launcher-publish.log`, `artifacts-installer-build.log`.
- No production API writes, physical serial scan, installed-service upgrade or production deployment performed. Existing uncommitted box-label changes were preserved and are present in the workspace build. No Git commit created.


## Physical COM3 to production acceptance (2026-11-17)

Production connection initially failed because namespace_id was zero and the configured node ID contained non-ASCII characters used in HTTP headers. Local configuration now uses namespace 2 and node FREEB-COM3-TEST. Credentials were retained locally and are not recorded here.

Four existing active warehouse bindings were explicitly configured as PACKING after user confirmation. USER_0006 physical badge scans reached COM3 but were rejected by the production legacy unique index uk_edge_scanner_binding_active_user: its existing binding 94 belongs to warehouse node 001 / Serial COM6. That warehouse binding and its work were preserved. Production schema was not modified.

At the user's request to use another account, COM3 was bound through the local input API to the existing unbound account hongchunhua, user 9, binding 98; default operation PACKING. The user subsequently performed a real hardware tracking scan.

Verified evidence:
- Local capture/event 8bd64a19-183e-4839-99ef-7e0935fe9979: uploaded, user 9, binding 98; no pending uploads.
- Production result record 139482: accepted, counted=true, validation_status=matched, local sales-order match.
- Tracking TH268605394996E; order 2611137HRXNY8S; sales_order_id 268561.
- Auto-created job 362, session 354, source scanner_auto, operation PACKING, user hongchunhua / Hong Chunhua, Serial COM3, node 11, device 14.
- Actual scan time 2026-11-17 13:52:03 Asia/Shanghai; center validation completed at 13:52:12.
- Production warehouse-scan-work page visibly shows the correct person/device/operation, one active job, accepted 1, pending 0, exceptions 0.

Remaining issue: job detail shows accepted count 1 but its recent-record list is empty. The records handler applies the configured personnel roster even when scan_job_id is supplied, while job listing does not apply that roster. This test account may be outside the configured personnel tags. No personnel authorization or scope was broadened for testing. The scan itself is confirmed persisted and counted by the independent per-capture results endpoint.

Historical local registration/device-sync dead letters remain preserved (21); their old HTTP 400 errors still mark local health degraded despite current successful registration/upload. No historical event was silently replayed or removed.
