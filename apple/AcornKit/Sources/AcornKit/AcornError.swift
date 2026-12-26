import Foundation

/// An error shown to people: always has a human `message`, usually a `hint`.
/// Server errors carry the server's own `message` and `hint` unchanged.
public struct AcornError: Error, LocalizedError, Hashable, Sendable {
    public var code: String
    public var message: String
    public var hint: String?
    /// HTTP status, when the error came from an HTTP response.
    public var status: Int?

    public init(code: String, message: String, hint: String? = nil, status: Int? = nil) {
        self.code = code
        self.message = message
        self.hint = hint
        self.status = status
    }

    public var errorDescription: String? { message }
    public var recoverySuggestion: String? { hint }

    /// The device token is no longer valid (revoked or server reset).
    public var isUnauthorized: Bool { status == 401 || code == "unauthorized" }
    /// The server could not be reached at all.
    public var isConnectivity: Bool { code.hasPrefix("network_") }
    /// The user limited what this device may do, and this is more.
    public var isDeviceLimit: Bool { code == "device_limited" }
    /// The same request can work later without the user: the server is away,
    /// starting or overloaded.
    public var canWait: Bool { isConnectivity && code != "network_bad_url" || [502, 503, 504].contains(status) }
    /// The server is about to stop and did nothing of what was asked.
    public var isStopping: Bool { code == "stopping" }

    /// The server does not have what the app asked for. It has no `status`:
    /// a 404 would say that the thing itself is gone.
    public static let olderServer = AcornError(code: "older_server", message: String(localized: "Your server is older than this app."),
                                               hint: String(localized: "Update it first: run acorn update on the server."))

    public static func from(_ error: any Error) -> AcornError {
        if let e = error as? AcornError { return e }
        if let e = error as? URLError { return .network(e) }
        if error is DecodingError {
            return AcornError(code: "bad_response", message: String(localized: "The server sent something this app does not understand."),
                              hint: String(localized: "Update the app and the server to the same version."))
        }
        if error is CancellationError {
            return AcornError(code: "cancelled", message: String(localized: "Canceled."))
        }
        let ns = error as NSError
        return AcornError(code: "unexpected", message: ns.localizedDescription, hint: ns.localizedRecoverySuggestion)
    }

    public static func network(_ e: URLError) -> AcornError {
        switch e.code {
        case .notConnectedToInternet, .networkConnectionLost, .dataNotAllowed:
            return AcornError(code: "network_offline", message: String(localized: "You're offline."), hint: String(localized: "Acorn reconnects by itself when the network is back."))
        case .cannotFindHost, .dnsLookupFailed:
            return AcornError(code: "network_host", message: String(localized: "Can't find the server."), hint: String(localized: "Check the address. On a tailnet, make sure Tailscale is on."))
        case .cannotConnectToHost:
            return AcornError(code: "network_refused", message: String(localized: "The server isn't answering."), hint: String(localized: "Check that `acorn serve` is running and the port is right."))
        case .timedOut:
            return AcornError(code: "network_timeout", message: String(localized: "The server took too long to answer."), hint: String(localized: "Check your connection and try again."))
        case .secureConnectionFailed, .serverCertificateUntrusted, .serverCertificateHasBadDate, .serverCertificateNotYetValid, .serverCertificateHasUnknownRoot:
            return AcornError(code: "network_tls", message: String(localized: "The server's certificate isn't trusted."), hint: String(localized: "Use http:// on a private network, or fix the certificate."))
        case .appTransportSecurityRequiresSecureConnection:
            return AcornError(code: "network_ats", message: String(localized: "This address needs a secure connection."), hint: String(localized: "Use an https:// address."))
        case .badURL, .unsupportedURL:
            return AcornError(code: "network_bad_url", message: String(localized: "That isn't a valid server address."), hint: String(localized: "Use something like http://my-server:7777."))
        case .cancelled:
            return AcornError(code: "cancelled", message: String(localized: "Canceled."))
        default:
            return AcornError(code: "network_error", message: String(localized: "Can't reach the server."), hint: e.localizedDescription)
        }
    }
}

/// The body of an error answer.
public struct ErrorEnvelope: Codable, Hashable, Sendable {
    public struct Body: Codable, Hashable, Sendable {
        public var code: String
        public var message: String
        public var hint: String?
    }
    public var error: Body
}
