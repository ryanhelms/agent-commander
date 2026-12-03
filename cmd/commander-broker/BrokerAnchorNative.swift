import Foundation

// Build only with the reviewed anchorbridge/anchor.h imported as the Clang
// bridging header and a matching same-process Go c-archive. Not wired into
// BrokerMain or packaging. The C ABI accepts a valid output pointer supplied
// here; arbitrary C pointers and fatal runtime failures are not recoverable.
final class NativeBrokerAnchorBackend: BrokerAnchorBackend {
    func open() -> (Int32, UInt64) {
        var handle: UInt64 = 0
        let status = ACBrokerAnchorOpen(&handle)
        return (status, handle)
    }

    func validate(_ handle: UInt64) -> Int32 {
        ACBrokerAnchorValidate(handle)
    }

    func close(_ handle: UInt64) -> Int32 {
        ACBrokerAnchorClose(handle)
    }
}
