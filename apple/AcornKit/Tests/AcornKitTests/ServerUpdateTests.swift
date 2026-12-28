import Foundation
import Testing
@testable import AcornKit

@Suite("Server update")
struct ServerUpdateTests {
    func read(_ json: String) throws -> ServerUpdate { try AcornJSON.decoder.decode(ServerUpdate.self, from: Data(json.utf8)) }

    @Test func theNewestOfBothIsOffered() throws {
        var s = try read(#"{"version":"0.3.0","latest":"0.4.0","newer":true,"checkedAt":null,"can":true,"busy":["Pip"],"state":"idle","at":null}"#)
        #expect(s.offered(deviceFound: nil) == "0.4.0")
        #expect(s.offered(deviceFound: "0.5.0") == "0.5.0")
        #expect(s.offered(deviceFound: "0.3.5") == "0.4.0")
        // Only a server that takes nightly versions hears of one.
        #expect(s.offered(deviceFound: "0.5.0-nightly.7") == "0.4.0")
        s.nightlies = true
        #expect(s.offered(deviceFound: "0.5.0-nightly.7") == "0.5.0-nightly.7")
        s.newer = false
        #expect(s.offered(deviceFound: "0.3.0") == nil)
    }

    @Test func aStateOfANewerServerIsNoError() throws {
        let s = try read(#"{"version":"0.3.0","state":"dreaming"}"#)
        #expect(s.state == .idle && !s.can && s.busy.isEmpty)
    }
}
