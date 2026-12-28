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
}
