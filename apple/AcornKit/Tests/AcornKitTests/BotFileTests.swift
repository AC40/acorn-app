import Foundation
import Testing
@testable import AcornKit

@Suite("Bot files") struct BotFileTests {
    @Test func onlyFindingsOfWhatIsChosen() throws {
        let json = #"{"name":"Pip","findings":[{"part":"bot","where":"Role","kind":"mail","text":"a"},{"part":"routine:r1","kind":"phone","text":"b"},{"part":"page:p1","kind":"server","text":"c"},{"part":"skill:s1","kind":"new kind","text":"d"}]}"#
        let s = try AcornJSON.decoder.decode(BotShare.self, from: Data(json.utf8))
        #expect(s.findings(for: BotShareChoice()).map(\.text) == ["a"])
        #expect(s.findings(for: BotShareChoice(routines: ["r1"], skills: ["s1"])).map(\.text) == ["a", "b", "d"])
        // A kind this app does not know is shown as the worst one.
        #expect(s.findings.last?.kind == .secret && s.findings.last?.isInSkill == true)
    }

    @Test func nothingIsOnBeforeAYes() throws {
        let sent = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(BotInstall(name: "A"))) as! [String: Any]
        #expect((sent["permissions"] as! [String: Bool]).values.allSatisfy { !$0 })
        for key in ["connections", "secrets", "skills", "replace"] { #expect((sent[key] as! [String]).isEmpty, "\(key)") }
    }

    @Test func aFileThatIsTooLargeIsNotRead() throws {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".acornbot")
        FileManager.default.createFile(atPath: url.path, contents: nil)
        defer { try? FileManager.default.removeItem(at: url) }
        let h = try FileHandle(forWritingTo: url)
        try h.truncate(atOffset: UInt64(BotFile.maxBytes) + 1) // sparse: takes no space
        try h.close()
        #expect(throws: AcornError.self) { try BotFile.data(of: url) }
    }
}
