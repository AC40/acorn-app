#if os(macOS)
import Foundation
import Testing
@testable import AcornUI

@Suite("Saving a file")
struct FileSaveTests {
    @Test func theOldFileStaysWhenTheNewOneCannotBeWritten() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "acorn-save-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let new = folder.appending(path: "new.txt"), place = folder.appending(path: "report.txt")
        try Data("new".utf8).write(to: new)
        try Data("old".utf8).write(to: place)
        await #expect(throws: (any Error).self) { try await FileExport.put(folder.appending(path: "gone.txt"), at: place) }
        #expect(try String(contentsOf: place, encoding: .utf8) == "old")
        try await FileExport.put(new, at: place)
        #expect(try String(contentsOf: place, encoding: .utf8) == "new")
        await #expect(throws: (any Error).self) { try await FileExport.put(new, at: folder.appending(path: "no/such/folder.txt")) }
    }
}
#endif
