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

    public static func from(_ error: any Error) -> AcornError {
        if let e = error as? AcornError { return e }
        if let e = error as? URLError { return .network(e) }
        if error is DecodingError {
            return AcornError(code: "bad_response", message: "The server sent something this app does not understand.",
                              hint: "Update the app and the server to the same version.")
        }
        if error is CancellationError {
            return AcornError(code: "cancelled", message: "Canceled.")
        }
        let ns = error as NSError
        return AcornError(code: "unexpected", message: ns.localizedDescription, hint: ns.localizedRecoverySuggestion)
    }

    public static func network(_ e: URLError) -> AcornError {
        switch e.code {
        case .notConnectedToInternet, .networkConnectionLost, .dataNotAllowed:
            return AcornError(code: "network_offline", message: "You're offline.", hint: "Acorn reconnects by itself when the network is back.")
        case .cannotFindHost, .dnsLookupFailed:
            return AcornError(code: "network_host", message: "Can't find the server.", hint: "Check the address. On a tailnet, make sure Tailscale is on.")
        case .cannotConnectToHost:
            return AcornError(code: "network_refused", message: "The server isn't answering.", hint: "Check that `acorn serve` is running and the port is right.")
        case .timedOut:
            return AcornError(code: "network_timeout", message: "The server took too long to answer.", hint: "Check your connection and try again.")
        case .secureConnectionFailed, .serverCertificateUntrusted, .serverCertificateHasBadDate, .serverCertificateNotYetValid, .serverCertificateHasUnknownRoot:
            return AcornError(code: "network_tls", message: "The server's certificate isn't trusted.", hint: "Use http:// on a private network, or fix the certificate.")
        case .appTransportSecurityRequiresSecureConnection:
            return AcornError(code: "network_ats", message: "This address needs a secure connection.", hint: "Use an https:// address.")
        case .badURL, .unsupportedURL:
            return AcornError(code: "network_bad_url", message: "That isn't a valid server address.", hint: "Use something like http://my-server:7777.")
        case .cancelled:
            return AcornError(code: "cancelled", message: "Canceled.")
        default:
            return AcornError(code: "network_error", message: "Can't reach the server.", hint: e.localizedDescription)
        }
    }
}
