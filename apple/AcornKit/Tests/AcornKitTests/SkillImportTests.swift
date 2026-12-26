import Foundation
import Testing
@testable import AcornKit

@Suite("Skill imports") struct SkillImportTests {
    @Test func readsAnImportAndIgnoresNewWords() throws {
        let json = #"{"id":"i","origin":{"url":"https://www.github.com/a/b/","commit":"0123456789ab","hash":"x"},"skills":[{"name":"trip","files":[{"path":"SKILL.md","size":3,"text":true},{"path":"run.sh","size":9,"program":true,"change":"added"},{"path":"old.sh","program":true,"change":"removed"},{"path":"x","change":"moved"}],"installed":true}]}"#
        let i = try AcornJSON.decoder.decode(SkillImport.self, from: Data(json.utf8))
        #expect(i.origin?.label == "github.com/a/b · 0123456" && i.problems.isEmpty)
        let s = try #require(i.skills.first)
        #expect(s.programs == 1 && s.installed && !s.same && s.leftOut.isEmpty)
        #expect(s.files.map(\.change) == [.none, .added, .removed, .none])
    }

    /// The list of skills has neither the files nor the origin.
    @Test func aSkillWithoutFilesStillReads() throws {
        let s = try AcornJSON.decoder.decode(Skill.self, from: Data(#"{"name":"trip"}"#.utf8))
        #expect(s.files == nil && s.origin == nil)
    }

    #if os(macOS)
    @Test func aPackedFolderKeepsWhichFilesCanRun() throws {
        let fm = FileManager.default
        let top = fm.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        let folder = top.appendingPathComponent("trip")
        try fm.createDirectory(at: folder.appendingPathComponent("scripts"), withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: top) }
        try Data("---\nname: trip\n---\n".utf8).write(to: folder.appendingPathComponent("SKILL.md"))
        let run = folder.appendingPathComponent("scripts/run")
        try Data("#!/bin/sh\n".utf8).write(to: run)
        try fm.setAttributes([.posixPermissions: 0o755], ofItemAtPath: run.path)

        let zip = top.appendingPathComponent("out.zip")
        try FolderZip.data(of: folder).write(to: zip)
        let p = Process(), out = Pipe()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/zipinfo")
        p.arguments = [zip.path]
        p.standardOutput = out
        try p.run()
        let list = String(decoding: out.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self).components(separatedBy: "\n")
        #expect(list.contains { $0.hasPrefix("-rwxr-xr-x") && $0.hasSuffix("trip/scripts/run") }, "\(list)")
        #expect(list.contains { $0.hasPrefix("-rw-") && $0.hasSuffix("trip/SKILL.md") }, "\(list)")
        // A zip goes as it is.
        #expect(try FolderZip.data(of: zip) == Data(contentsOf: zip))
    }

    @Test func aHugeFolderIsNotPacked() throws {
        let fm = FileManager.default
        let folder = fm.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try fm.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: folder) }
        let big = folder.appendingPathComponent("big")
        fm.createFile(atPath: big.path, contents: nil)
        let h = try FileHandle(forWritingTo: big)
        try h.truncate(atOffset: UInt64(FolderZip.maxBytes) + 1) // sparse: takes no space
        try h.close()
        #expect(throws: AcornError.self) { try FolderZip.data(of: folder) }
    }
    #endif
}
