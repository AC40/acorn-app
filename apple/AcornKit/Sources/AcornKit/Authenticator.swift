public enum AuthKind: Hashable, Sendable {
    case faceID, touchID, opticID
    case passcode
    case none
}

public enum AuthResult: Hashable, Sendable {
    case passed
    case cancelled
    case unavailable
    case failed(String)
}

@MainActor public protocol Authenticator: Sendable {
    func kind() -> AuthKind
    func ask(reason: String) async -> AuthResult
}
