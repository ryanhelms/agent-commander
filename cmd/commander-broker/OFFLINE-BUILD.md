# Offline broker diagnostic build

`packaging/broker_offline.py` builds the inactive macOS broker diagnostic and
its Go anchor bridge for explicitly selected architectures. It takes absolute
paths to Go, clang, Swift, lipo, the macOS SDK and one or more local Go proxy
roots. The local proxies must contain the pinned modules needed by the build;
missing inputs fail without a network fallback. Go module archives and module
files copied into the build stage are checked against the checkout's `go.sum`.
Run `python3 -B packaging/broker_offline.py --help` for the required arguments;
repeat `--arch` and `--offline-proxy` to provide multiple values.

The builder prints a new retained directory under `/private/tmp` before work
continues. It does not remove this directory or publish or install its output.
After building the combined anchor-linked binary, it exclusively creates two
independent executable input files, `commander-broker` and
`commander-broker-client`. It compares their complete contents with that same
combined binary and checks the requested architectures on each before reporting
the pair. Each input must be nonempty and strictly smaller than 64 MiB, matching
the staged guard's current pre-sign limit. Signing can increase the size, so a
future signed-artifact check must enforce its own limit again. A failure may
leave partial files in the retained stage. The original
`diagnostic without explicit codesign` output remains available on success.
Later role-specific signing must sign each copy separately; these files do not
yet carry verified role signatures. The caller must keep the stage stable: these
checks do not fence changes by another process running as the same user.
The stage is for non-secret development artifacts only; it is not a location
for credentials, grants, policy or any other security state. The subprocess
environment does not assign or inherit `HOME`. Go and compiler tools may
perform their own temporary housekeeping.

The selected toolchain, source checkout and same-user stage are trusted for
this development build. A local proxy prevents Go module downloads, but does
not provide an operating-system network boundary for subprocesses. The build
does not invoke `codesign`; the linker may add an ad-hoc signature. It does not
prove distribution identity, authenticated IPC, checkout exclusion, worker
isolation or permission to persist protected state.

For the source-only tests, run from the checkout root:

```sh
python3 -B packaging/test_broker_offline_isolated_memory.py
```

The test bodies use synthetic metadata and mocks. The tests do not run the
compiler or create build stages. `make test-broker-offline` runs the same suite,
and is also part of `test-native-ci`. A `make` invocation still evaluates the
optional Git-common `agent-commander-signing.mk` include and SDK workspace
setup, which can write `dist/go.work`; this target does not sign. A real build
still requires independently reviewed toolchain and local proxy inputs.
