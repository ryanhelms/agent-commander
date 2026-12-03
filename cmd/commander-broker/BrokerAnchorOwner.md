# Unwired broker anchor owner

The Swift owner wraps the process-local anchor C ABI and serializes validation,
close and deinitialization. It retires its handle after a failed validation or
any close attempt. The native adapter expects the reviewed `anchorbridge/anchor.h`
as a Clang bridging header and the matching Go archive linked into the same
process. Nothing here changes `BrokerMain`, packaging, installation or policy.

The backend is a trusted in-process component, must not re-enter the owner,
must return a zero handle on failed open, and must retire handles on failed
validation. A nonzero handle returned on failure is an ownership-contract
violation; this owner cannot safely close the unverified handle. Calls are
synchronous and can block, including during best-effort deinitialization. An invalid C pointer or
fatal runtime failure may crash the process. A successful anchor check does
not establish checkout exclusion, a trusted signer, an authenticated session,
worker isolation, a durable store or authorization. No record operations are
available. The archive, ABI/header match, signed linkage and lifecycle remain
to be verified on each supported architecture before integration.

`BrokerAnchorOwnerTests.swift` is a standalone fake-backend test source; its
tests create no files or external processes. `BrokerAnchorNativeSmoke.swift`
is a separate non-secret smoke source: it refuses to run as root and expects
unavailable before the native anchor opens a path. Both passed as unsigned
standalone programs on one arm64 Mac using a locally built C archive. Build
tooling and OS-managed resources have their own side effects and are not
covered by the test-body descriptions. Neither source proves successful
privileged access or behavior on other architectures.

Unsigned arm64 and x86_64 builds also linked the actual diagnostic `BrokerMain`
with the owner, native adapter and matching archives, exposed the three bridge
symbols and reported a macOS 26.0 minimum. The build must set the same
deployment target for both Go/cgo and Swift: a preliminary build using the
compiler default produced newer archive objects and linker warnings. Neither
diagnostic executable was run or installed, and the owner is not called by its
entry point. The x86_64 build was cross-compiled, not run. These builds do not
establish signed product packaging or a broker trust boundary.
