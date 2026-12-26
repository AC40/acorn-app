import AcornKit
import Foundation

/// For pictures and tests: answers without a dialog.
public final class FakeAuthenticator: Authenticator, @unchecked Sendable {
    private let lock = NSLock()
    private var _kind: AuthKind
    private var _result: AuthResult
    private var _asked = 0

    public init(_ kind: AuthKind = .faceID, answers result: AuthResult = .passed) {
        _kind = kind
        _result = result
    }

    public var result: AuthResult {
        get { lock.withLock { _result } }
        set { lock.withLock { _result = newValue } }
    }
    public var asked: Int { lock.withLock { _asked } }
    public func kind() -> AuthKind { lock.withLock { _kind } }
    public func ask(reason: String) async -> AuthResult {
        lock.withLock {
            _asked += 1
            return _result
        }
    }
}
