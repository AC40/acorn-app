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
        // The first time the server downloads 28 MB.
        try await request(.post, "/api/voice/print", data: sound, contentType: "audio/wav", timeout: 330)
    }

    func forgetVoice() async throws { try await send(.delete, "/api/voice/print") }
}
