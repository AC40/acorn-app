import LocalAuthentication
import SwiftUI

extension AuthKind {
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
    static let code = String(localized: "Password")
    static let device = "Mac"
    #else
    static let code = String(localized: "Passcode")
    static let device = UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone"
    #endif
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
            return error?.code == LAError.passcodeNotSet.rawValue ? .unavailable : .failed(error?.localizedDescription ?? String(localized: "Authentication isn’t available right now."))
        }
        do {
            return try await c.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) ? .passed : .failed(String(localized: "That didn't work. Try again."))
        } catch {
            switch (error as? LAError)?.code {
            case .userCancel, .appCancel, .systemCancel, .notInteractive: return .cancelled
            case .passcodeNotSet: return .unavailable
            default: return .failed(error.localizedDescription)
            }
        }
    }
}
