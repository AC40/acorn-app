import Foundation
import Testing
@testable import AcornApple
import AppleFixtures

@Suite struct ParserTests {
    private func mail(_ s: String) -> MIMEMessage { MIMEMessage(Data(s.replacingOccurrences(of: "\n", with: "\r\n").utf8)) }

    @Test func plainAndEncodings() {
        #expect(mail("Subject: a\n\nHello\n").text == "Hello")
        #expect(mail("Content-Type: text/plain; charset=utf-8\nContent-Transfer-Encoding: quoted-printable\n\nGr=C3=BC=C3=9Fe aus K=\n=C3=B6ln =E2=82=AC5\n").text == "Grüße aus Köln €5")
        #expect(mail("Content-Type: text/plain; charset=\"iso-8859-1\"\nContent-Transfer-Encoding: quoted-printable\n\nGr=FC=DFe =80\n").text == "Grüße €")
        #expect(mail("Content-Type: text/plain;\n charset=utf-8\nContent-Transfer-Encoding: base64\n\n\(Data("Zeile 1\nZeile 2".utf8).base64EncodedString())\n").text == "Zeile 1\nZeile 2")
        #expect(MIMEMessage(Data()).text == "")
    }

    @Test func partsAndAttachments() {
        let m = mail("""
        Content-Type: multipart/mixed; boundary="out"

        --out
        Content-Type: multipart/alternative; boundary=in

        --in
        Content-Type: text/plain

        The plain text.
        --in
        Content-Type: text/html

        <p>The <b>HTML</b> text.</p>
        --in--
        --out
        Content-Type: application/pdf; name="=?utf-8?B?\(Data("Übersicht.pdf".utf8).base64EncodedString())?="
        Content-Disposition: attachment
        Content-Transfer-Encoding: base64

        AAAA
        --out
        Content-Type: image/png
        Content-Disposition: attachment; filename*0*=utf-8''a%20long; filename*1*=%20name.png

        x
        --out--
        """)
        #expect(m.text == "The plain text.")
        #expect(m.attachments == ["Übersicht.pdf", "a long name.png"])
    }

    @Test func prefersHTMLWhenThePlainPartIsBad() {
        func alternative(_ plain: String) -> String {
            mail("Content-Type: multipart/alternative; boundary=b\n\n--b\nContent-Type: text/plain\n\n\(plain)\n--b\nContent-Type: text/html\n\n<div>Good</div>\n--b--").text
        }
        #expect(alternative(" ") == "Good")
        #expect(alternative("<strong>Bad</strong>") == "Good")
        #expect(alternative("a < b") == "a < b")
        #expect(mail("Content-Type: text/plain\n\n<p>One</p>\nTwo").text == "One\n\nTwo")
        // A mail that was cut off in the middle.
        #expect(mail("Content-Type: multipart/mixed; boundary=b\n\n--b\nContent-Type: text/plain\n\nStart of").text == "Start of")
    }

    @Test func html() {
        let t = HTMLText.plain("""
        <html><head><title>x</title><style>p{color:red}</style></head><body><!-- no --><p>Hi&nbsp;Anna,</p>
        <ul><li>one &amp; two<li>5 &lt; 6 &#8364; &#x1F600;</ul><script>alert("</p>")</script>
        <a href="https://example.org/a?b=1&amp;c=2">Open</a> <a href="https://example.org">https://example.org</a><br>end</body></html>
        """)
        #expect(t == "Hi Anna,\n\n- one & two\n- 5 < 6 € 😀\nOpen (https://example.org/a?b=1&c=2) https://example.org\nend")
        #expect(HTMLText.plain("<p>open tag <b") == "open tag")
        // Senders forget to escape: only a letter, "/", "!" or "?" makes "<" a tag.
        #expect(HTMLText.plain("<p>Price < 100 Euro, order now</p>") == "Price < 100 Euro, order now")
        #expect(HTMLText.plain("I <3 this<br>Next") == "I <3 this\nNext" && HTMLText.plain("a <") == "a <")
    }

    @Test func emlx() {
        let body = "Content-Type: text/plain\n\nHello"
        #expect(MIMEMessage(emlx: Data("\(body.utf8.count)   \n\(body)<?xml version=\"1.0\"?>".utf8)).text == "Hello")
        #expect(MIMEMessage(emlx: Data("999999\n\(body)".utf8)).text == "Hello")
    }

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
        let e = OSAScript.error("0:5: execution error: Not authorized to send Apple events to Mail. (-1743)\n", app: .mail)
        #expect(e.code == .permissionDenied && e.message.contains("Automation › Acorn › Mail"))
        #expect(OSAScript.error("12:40: execution error: Mail did not accept the mail. (-2700)", app: .mail).message == "Mail: Mail did not accept the mail.")
        #expect(OSAScript.error("execution error: Messages got an error: AppleEvent timed out. (-1712)", app: .messages).message.contains("not known"))
    }

    /// Runs the real runner with scripts that talk to no app.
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

    /// The scripts are valid for the apps' dictionaries. osacompile reads
    /// the dictionary from the app's files and starts nothing.
    @Test(arguments: [AppleScripts.newNote, AppleScripts.sendMail, AppleScripts.sendMessage]) func scriptsCompile(_ script: String) throws {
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
