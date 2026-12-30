import Foundation
import Testing
@testable import AcornKit

struct PickedFileTests {
    @Test func thePickedFileIsMeasuredWhenItIsRead() throws {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".acornbot")
        defer { try? FileManager.default.removeItem(at: url) }
        try Data("bot".utf8).write(to: url)
        #expect(try BotFile.data(of: url) == Data("bot".utf8) && FolderZip.data(of: url) == Data("bot".utf8))
        let h = try FileHandle(forWritingTo: url)
        try h.truncate(atOffset: UInt64(max(BotFile.maxBytes, FolderZip.maxBytes)) + 1)
        try h.close()
        #expect(throws: AcornError.self) { try BotFile.data(of: url) }
        #expect(throws: AcornError.self) { try FolderZip.data(of: url) }
    }

    @Test func aSkillFileIsMeasuredBeforeItIsRead() throws {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".md")
        defer { try? FileManager.default.removeItem(at: url) }
        let largest = String(repeating: "a", count: 256 * 1024)
        try Data(largest.utf8).write(to: url)
        #expect(try SkillInstructions.read(url) == largest)
        try Data((largest + "a").utf8).write(to: url)
        let tooLarge = #expect(throws: AcornError.self) { try SkillInstructions.read(url) }
        #expect(tooLarge?.code == "too_large" && tooLarge?.hint?.contains("256") == true)
        try Data([0xFF, 0xFE, 0x00]).write(to: url)
        let noText = #expect(throws: AcornError.self) { try SkillInstructions.read(url) }
        #expect(noText?.code == "invalid_input")
    }
}
