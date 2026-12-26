/// How a device checks that it is its owner.
public enum AuthKind: Hashable, Sendable {
    case faceID, touchID, opticID
    /// No biometrics set up: the code (iPhone) or the password (Mac).
    case passcode
    /// The device has no code: nothing to check against.
    case none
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
/// the real one shows the system's dialog. It is here and not beside the real
/// one, so that the made-up one builds without the views.
@MainActor public protocol Authenticator: Sendable {
    func kind() -> AuthKind
    func ask(reason: String) async -> AuthResult
}
