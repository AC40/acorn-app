import Foundation

/// The text behind "Save Diagnostics…". The server writes its part and takes
/// out what is private; docs/PRIVACY.md lists all parts.
public enum Diagnostics {
    /// What the app got from the server.
    public enum Server: Equatable, Sendable {
        case text(String)
        /// `code` says why, such as "network_offline".
        case silent(code: String)
    }

    public static func text(app: FeedbackReport.About, server: Server, unread: [String]) -> String {
        let (state, rest) = switch server {
        case .text(let t): ("the server answers", "\n" + t)
        case .silent(let code): ("the server sent no diagnostics (\(code))", "")
        }
        return (["App", app.line, state] + unread.map { "not understood: \($0)" }).joined(separator: "\n  ") + "\n" + rest
    }
}

extension APIClient {
    private struct Text: Codable, Sendable { var text: String }
    private struct Log: Codable, Sendable { var detailed: Bool }

    /// The part of the server. It never throws: a server that does not answer
    /// is what the user wants to report.
    public func diagnostics() async -> Diagnostics.Server {
        do {
            let t: Text = try await request(.get, "/api/diagnostics")
            return .text(t.text)
        } catch {
            return .silent(code: AcornError.from(error).code)
        }
    }

    /// Whether the server writes down every small step.
    public func detailedLog() async throws -> Bool {
        let l: Log = try await request(.get, "/api/log")
        return l.detailed
    }

    public func setDetailedLog(_ on: Bool) async throws -> Bool {
        let l: Log = try await request(.patch, "/api/log", body: Log(detailed: on))
        return l.detailed
    }
}
