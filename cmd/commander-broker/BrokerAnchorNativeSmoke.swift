import Darwin
import Foundation

// Standalone non-secret diagnostic only. Never run this smoke as root: the
// non-root branch must fail before the native anchor opens a filesystem path.
@main enum BrokerAnchorNativeSmoke {
    static func main() {
        guard geteuid() != 0 else {
            fputs("non-root execution required\n", stderr)
            exit(77)
        }
        do {
            _ = try BrokerAnchorOwner(backend: NativeBrokerAnchorBackend())
            fputs("unexpected anchor availability\n", stderr)
            exit(1)
        } catch BrokerAnchorError.unavailable {
            print("non-root anchor unavailable")
            exit(0)
        } catch {
            fputs("unexpected anchor result\n", stderr)
            exit(1)
        }
    }
}
