import Foundation

public enum Diagnostics {
    public enum Server: Equatable, Sendable {
        case text(String)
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

    public func diagnostics() async -> Diagnostics.Server {
        do {
            let t: Text = try await request(.get, "/api/diagnostics")
            return .text(t.text)
        } catch {
            return .silent(code: AcornError.from(error).code)
        }
    }

    public func detailedLog() async throws -> Bool {
        let l: Log = try await request(.get, "/api/log")
        return l.detailed
    }

    public func setDetailedLog(_ on: Bool) async throws -> Bool {
        let l: Log = try await request(.patch, "/api/log", body: Log(detailed: on))
        return l.detailed
    }
}
