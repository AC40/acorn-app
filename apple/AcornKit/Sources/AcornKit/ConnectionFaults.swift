import Foundation

public final class ConnectionFaults: @unchecked Sendable {
    @TaskLocal public static var current: ConnectionFaults?

    private let lock = NSLock()
    private var found = false

    public init() {}

    public var seen: Bool { lock.withLock { found } }
    public func forget() { lock.withLock { found = false } }

    public static func note(_ error: AcornError) {
        guard error.canWait, let current else { return }
        current.lock.withLock { current.found = true }
    }
}
