import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Answers on an approval card")
struct ApprovalCardTests {
    private func request(_ more: String = "") throws -> ApprovalRequest {
        try AcornJSON.decoder.decode(ApprovalRequest.self, from: Data(#"""
        {"id":"a","botId":"b","threadId":"t","itemId":"i","turnId":"u","title":"Send an email","kind":"mail","risk":"low","options":[],"state":"pending",
         "createdAt":"2026-12-18T12:00:00Z"\#(more)}
        """#.utf8))
    }

    /// The rule goes out with the mail as the bot wrote it, so a change could not go with it.
    @Test func aMailIsNotChangedWhileARuleIsChosen() throws {
        let r = try request()
        #expect(ApprovalCard.canEditEmail(r, busy: false, panel: .none))
        #expect(ApprovalCard.canEditEmail(r, busy: false, panel: .deny))
        #expect(!ApprovalCard.canEditEmail(r, busy: false, panel: .always))
        #expect(!ApprovalCard.canEditEmail(r, busy: true, panel: .none))
    }

    @Test func saysHowLongTheNewRuleCounts() throws {
        func words(_ end: String?) throws -> String {
            var r = try request(#","decidedBy":"iPhone","ruleId":"r1""#)
            r.state = .allowed
            r.ruleEnd = end
            return ApprovalWords.state(r)
        }
        #expect(try words(nil) == "Always allowed on iPhone")
        #expect(try words("always") == "Always allowed on iPhone")
        #expect(try words("hour") == "Allowed for 1 hour on iPhone")
        #expect(try words("today") == "Allowed for today on iPhone")
        #expect(try words("task") == "Allowed until this is done on iPhone")
        // From a newer server: no promise about how long.
        #expect(try words("week") == "Allowed on iPhone")
    }
}
