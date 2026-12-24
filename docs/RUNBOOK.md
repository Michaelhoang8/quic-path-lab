# Runbook

## Inspect an existing run

Run `go run -mod=vendor ./cmd/pathlab -serve`, then open `http://127.0.0.1:8851`. Select a capture. The time axis uses the run's monotonic journal clock. Green marks the fault-arm transition; a shaded window marks a configured blackout. Vertical offsets simply separate overlapping datagram marks; they are not another measured quantity.

The stream chart displays cumulative verified bytes read by the client. Choose an event row with the mouse or Enter to inspect its exact sequence, stream/datagram ID, encrypted-byte hash and linked ledger records. Download the JSON result or either sanitized native endpoint qlog. Test boundaries exposes the scope and the six actually executed certificate/stream-credit checks.

## Run a new experiment

Choose a path condition and select **Run experiment**. Only fixed presets are accepted. The page polls live journal state; runs are short, so some hosts may finish between polls. No simulated progress is inserted. **Cancel run** cancels the owning context and closes sockets/workers; it is not the same as the fixture's “cancel one stream” experiment.

Live results are written under `runtime/runs/`. The current process lists its own live runs. On restart it reloads the explicit `-recorded` suite, not an unbounded scan of all previous temporary runs. To create a reusable suite:

```sh
go run -mod=vendor ./cmd/pathlab -suite -repetitions 3 -output runtime/my-suite
python scripts/reconcile.py --runs runtime/my-suite --output runtime/my-suite-check.json
go run -mod=vendor ./cmd/pathlab -serve -recorded runtime/my-suite
```

Use a fresh suite output path. Journals are create-exclusive; overwriting an existing immutable run is an error. Repetitions are bounded from 1 to 5. A single profile is `go run -mod=vendor ./cmd/pathlab -profile loss -output runtime/one-run`.

## Diagnose a failed gate

1. Open `result.json` and inspect the failed assertion and individual stream error codes. Expected persistent-blackout timeouts are different from a baseline timeout.
2. Reconcile the run's journal. Each ingress needs one terminal record. Capacity errors indicate the lab could not apply only the intended profile; do not reinterpret them as injected loss.
3. Compare injected datagram drops with native QUIC loss declarations, remembering they use different units. Inspect packet-number space and ACK ranges in the qlogs.
4. Compare stream progress before and after an outage. The maximum progress gap excludes time before the first and after the last read; it is not a general stall-duration detector.
5. Check host load and scheduler behavior. Pacing, timers, ACK decisions and crypto all run on one host. Keep failed captures and rerun into a new directory rather than editing results.

A zero measured baseline proxy delay is possible when two operations share an observable host clock tick. It does not mean zero physical transit time. The deliberate 3 ms pacing caps application send rate, so do not interpret goodput as network capacity.

## Checks and capture

```sh
go test -mod=vendor -count=1 -timeout=90s ./...
go test -mod=vendor -race -count=1 -timeout=90s ./...
go vet -mod=vendor ./...
python -m unittest discover -s scripts -p 'test_*.py' -v
python -m venv .venv
# Activate the environment using your shell, then:
python -m pip install -r requirements-qa.txt
python -m playwright install chromium
npm ci --ignore-scripts
npm run format:check
go build -mod=vendor -o runtime/pathlab ./cmd/pathlab
python scripts/browser_check.py --binary runtime/pathlab
```

Windows builds use `runtime/pathlab.exe`. The race detector needs a compatible C compiler; local retained Windows execution used LLVM-MinGW clang. Linux CI runs race checks explicitly. Browser capture needs FFmpeg and ffprobe on PATH. The script starts its own service on `127.0.0.1:8852`, records actual browser interactions and terminates only that subprocess. `--external --url http://127.0.0.1:8851` uses an already running service, but copying the live capture assumes the script-owned `runtime/browser-runs` output.

The browser suite writes screenshots and MP4 under `evidence/`; use a disposable checkout if preserving the original retained captures. Its HTML-like fixture is a route-intercepted response only and never modifies the source run data.

## Cleanup and upgrade

Ctrl-C joins owned workers and stops the HTTP server. Never terminate unrelated processes just because they use Go or a nearby port. Temporary outputs, private raw qlogs and caches are confined to ignored `runtime/`; remove that directory only after verifying its absolute location and preserving any wanted results.

For a dependency upgrade, review official changes, update module pins and vendored licences, inspect the new qlog schema for credentials, then rerun race checks, all profiles, independent reconciliation, mutations and browser capture. Do not silently reuse old evidence as if it came from the upgraded implementation.
