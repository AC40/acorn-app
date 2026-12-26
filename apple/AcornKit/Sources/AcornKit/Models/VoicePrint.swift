import Foundation

/// Whether the user has taught their voice, so that a call can tell them from
/// other people. The server never sends the print itself.
public struct VoicePrint: Codable, Hashable, Sendable {
    public var taught: Bool
    public var at: Date?

    public init(taught: Bool, at: Date? = nil) {
        self.taught = taught
        self.at = at
    }
}

public extension APIClient {
    /// Makes the voice print of a recording (WAV) and replaces an older one.
    func teachVoice(_ sound: Data) async throws -> VoicePrint {
        var req = try makeRequest(.post, "/api/voice/print", body: sound, contentType: "audio/wav")
        req.timeoutInterval = 330 // the first time the server downloads 28 MB
        let out = try await raw(req)
        do { return try AcornJSON.decoder.decode(VoicePrint.self, from: out) } catch { throw AcornError.from(error) }
    }

    func forgetVoice() async throws { try await send(.delete, "/api/voice/print") }
}
