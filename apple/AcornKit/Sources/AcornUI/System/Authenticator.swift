import LocalAuthentication
import SwiftUI

/// How this device checks that it is its owner.
public enum AuthKind: Hashable, Sendable {
    case faceID, touchID, opticID
    /// No biometrics set up: the code (iPhone) or the password (Mac).
    case passcode
    /// The device has no code: nothing to check against.
    case none

    public var title: String {
        switch self {
        case .faceID: "Face ID"
        case .touchID: "Touch ID"
        case .opticID: "Optic ID"
        case .passcode, .none: Self.code
        }
    }

    public var symbol: String {
        switch self {
        case .faceID: "faceid"
        case .touchID: "touchid"
        case .opticID: "opticid"
        case .passcode, .none: "lock.fill"
        }
    }

    #if os(macOS)
    static let code = "Password"
    static let device = "Mac"
    #else
    static let code = "Passcode"
    static let device = UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone"
    #endif
}

public enum AuthResult: Hashable, Sendable {
    case passed
    /// The user closed the question.
    case cancelled
    /// The device has no code any more.
    case unavailable
    case failed(String)
}

/// Asks for the owner of the device. Tests and pictures use a made-up one:
/// the real one shows the system's dialog.
public protocol Authenticator: Sendable {
    func kind() -> AuthKind
    func ask(reason: String) async -> AuthResult
}

public struct DeviceAuthenticator: Authenticator {
    public init() {}

    public func kind() -> AuthKind {
        let c = LAContext()
        var error: NSError?
        guard c.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else { return .none }
        guard c.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &error) else { return .passcode }
        return switch c.biometryType {
        case .faceID: .faceID
        case .touchID: .touchID
        case .opticID: .opticID
        default: .passcode
        }
    }

    public func ask(reason: String) async -> AuthResult {
        let c = LAContext()
        var error: NSError?
        // Biometrics first, then the code of the device: the policy does both.
        guard c.canEvaluatePolicy(.deviceOwnerAuthentication, error: &error) else {
            return error?.code == LAError.passcodeNotSet.rawValue ? .unavailable : .failed(error?.localizedDescription ?? "This device can't check who you are now.")
        }
        do {
            return try await c.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) ? .passed : .failed("That didn't work. Try again.")
        } catch {
            switch (error as? LAError)?.code {
            case .userCancel, .appCancel, .systemCancel, .notInteractive: return .cancelled
            case .passcodeNotSet: return .unavailable
            default: return .failed(error.localizedDescription)
            }
        }
    }
}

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
