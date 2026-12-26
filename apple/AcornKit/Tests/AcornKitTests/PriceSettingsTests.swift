import Foundation
import Testing
@testable import AcornKit

struct PriceSettingsTests {
    @Test func readsAndWrites() throws {
        let s = try AcornJSON.decoder.decode(PriceSettings.self, from: Data(#"{"refresh":true,"asOf":"2026-12-24"}"#.utf8))
        #expect(s.refresh && s.asOf == "2026-12-24")
        #expect(try String(decoding: AcornJSON.encoder.encode(PriceSettings(refresh: false)), as: UTF8.self).contains("\"refresh\":false"))
    }
}
