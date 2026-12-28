import Foundation

public struct VoicePrint: Codable, Hashable, Sendable {
    public var taught: Bool
    public var at: Date?

    public init(taught: Bool, at: Date? = nil) {
        self.taught = taught
        self.at = at
    }
}

public extension APIClient {
    func teachVoice(_ sound: Data) async throws -> VoicePrint {
        try await request(.post, "/api/voice/print", data: sound, contentType: "audio/wav", timeout: 330)
    }

    func forgetVoice() async throws { try await send(.delete, "/api/voice/print") }
}
