import Foundation
import Testing
@testable import AcornKit

@Suite("Notifications through ntfy")
struct NtfyTests {
    @Test func readsTheSettingsOfAnyServer() throws {
        let s = try AcornJSON.decoder.decode(NtfySettings.self, from: Data(#"{"enabled":true,"server":"https://ntfy.example.com:8443","topic":"t1"}"#.utf8))
        #expect(s.enabled && !s.fullText && !s.hasToken && s.problem == nil)
        #expect(!s.isPublicServer && s.host == "ntfy.example.com")
    }

    @Test func sendsOnlyWhatChanges() throws {
        let raw = try AcornJSON.encoder.encode(NtfyInput(topic: ""))
        #expect(String(data: raw, encoding: .utf8) == #"{"topic":""}"#)
    }
}
