import Foundation
import Testing
@testable import AcornKit

@Suite("Memory imports") struct MemoryImportTests {
    @Test func readsAList() throws {
        let json = #"{"items":[{"text":"a","kind":"core"},{"text":"b","kind":"new"},{"text":"c","known":"C"},{"text":"d","secret":true}],"prose":true}"#
        let l = try AcornJSON.decoder.decode(MemoryImportList.self, from: Data(json.utf8))
        #expect(l.items.map(\.kind) == [.core, .fact, .fact, .fact] && l.prose && l.leftOut == 0)
        #expect(l.items.map(\.isWanted) == [true, true, false, false])
        #expect(try AcornJSON.decoder.decode(Memory.self, from: Data(#"{"id":"m","kind":"fact","content":"x","source":"imported","createdAt":"2026-12-22T07:00:12Z","updatedAt":"2026-12-22T07:00:12Z"}"#.utf8)).source == .imported)
    }

    @Test func aFileMustBeTextAndNotTooLong() throws {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: url) }
        try Data("- Grüße\n".utf8).write(to: url)
        #expect(try MemoryImportText.read(url) == "- Grüße\n")
        try Data([0xff, 0xfe, 0x00, 0xd8]).write(to: url)
        #expect(throws: AcornError.self) { try MemoryImportText.read(url) }
        try Data(count: MemoryImportText.maxBytes + 1).write(to: url)
        #expect(throws: AcornError.self) { try MemoryImportText.read(url) }
    }
}
