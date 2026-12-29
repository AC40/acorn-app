import Foundation
import Testing
@testable import AcornApple
import AppleFixtures

@Suite struct ParserTests {
    @Test func notes() {
        #expect(NoteBody.text(FixtureDatabases.noteData("Title\nÄpfel \u{FFFC} end")) == "Title\nÄpfel [attachment] end")
        #expect(NoteBody.text(Data([1, 2, 3])) == nil)
        #expect(NoteBody.text(FixtureDatabases.noteData("cut").dropLast(12)) == nil)
    }

    @Test(arguments: [1, 5, 127, 128, 200, 255, 256, 5000, 70000]) func typedStream(_ n: Int) {
        let text = "ä" + String(repeating: "x", count: n - 1)
        #expect(TypedStream.string(FixtureDatabases.attributedBody(text)) == text)
    }

    @Test func typedStreamRubbish() {
        #expect(TypedStream.string(Data()) == nil)
        #expect(TypedStream.string(Data("NSString+\u{7f}ab".utf8)) == nil)
    }

    @Test func scriptErrors() {
        let e = OSAScript.error("0:5: execution error: Not authorized to send Apple events to Notes. (-1743)\n", app: .notes)
        #expect(e.code == .permissionDenied && e.message.contains("Automation › Acorn › Notes"))
        #expect(OSAScript.error("12:40: execution error: The folder is gone. (-2700)", app: .notes).message == "Notes: The folder is gone.")
        #expect(OSAScript.error("execution error: Messages got an error: AppleEvent timed out. (-1712)", app: .messages).message.contains("not known"))
    }

    @Test func scriptArgumentsAreOnlyText() async throws {
        let odd = "-e \"quoted\" 'x' \\ \n& quit 😀"
        let r = try await OSAScript().run("on run argv\nreturn item 1 of argv\nend run", [odd], app: .notes)
        #expect(r == odd)
        await #expect(throws: AppleDataError(.failed, "Notes: Broken")) { try await OSAScript().run("error \"Broken\"", [], app: .notes) }
    }

    @Test func aScriptCancelledBeforeItStartsNeverRuns() async {
        let mark = FileManager.default.temporaryDirectory.appending(path: "acorn-script-\(UUID())")
        defer { try? FileManager.default.removeItem(at: mark) }
        let task = Task {
            withUnsafeCurrentTask { $0?.cancel() }
            return try await OSAScript().run("on run {f}\ndo shell script \"touch \" & quoted form of f\nend run", [mark.path], app: .notes)
        }
        await #expect(throws: CancellationError.self) { try await task.value }
        #expect(!FileManager.default.fileExists(atPath: mark.path))
    }

    @Test(arguments: [AppleScripts.newNote, AppleScripts.sendMessage]) func scriptsCompile(_ script: String) throws {
        let p = Process(), err = Pipe(), out = FileManager.default.temporaryDirectory.appending(path: "\(UUID()).scpt")
        defer { try? FileManager.default.removeItem(at: out) }
        p.executableURL = URL(filePath: "/usr/bin/osacompile")
        p.arguments = ["-e", script, "-o", out.path]
        p.standardError = err
        try p.run()
        let problem = String(decoding: try err.fileHandleForReading.readToEnd() ?? Data(), as: UTF8.self)
        p.waitUntilExit()
        #expect(p.terminationStatus == 0, "\(problem)")
    }
}
