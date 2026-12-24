import Foundation
import Testing
@testable import AcornKit

struct SpeechModelTests {
    @Test func dictationGoesToTheCursor() {
        var d = DictationDraft(text: "Hello  bye", cursor: 6)
        d.say("dear")
        #expect(d.text == "Hello dear bye" && d.cursor == 10)
        d.say("dear Ada,")
        #expect(d.text == "Hello dear Ada, bye" && d.count == 2)
        #expect(d.original == "Hello  bye")

        var middle = DictationDraft(text: "ab", cursor: 1)
        middle.say("X")
        #expect(middle.text == "a X b")
        var empty = DictationDraft(text: "", cursor: nil)
        empty.say("Hi 👋🏽")
        #expect(empty.text == "Hi 👋🏽" && empty.cursor == empty.text.utf16.count)
        var end = DictationDraft(text: "Note:", cursor: 99)
        end.say("Hi")
        #expect(end.text == "Note: Hi")
        end.say("")
        #expect(end.text == "Note:")
    }

    @Test func typingWhileDictating() {
        var d = DictationDraft(text: "To ", cursor: nil)
        d.say("Ada")
        let e1 = d.edited(to: "To Ada")
        #expect(!e1)
        // Behind the words.
        let e2 = d.edited(to: "To Ada!")
        #expect(!e2)
        d.say("Ada and Ben")
        #expect(d.text == "To Ada and Ben!" && d.original == "To !")
        // Before them.
        let e3 = d.edited(to: "Mail to Ada and Ben!")
        #expect(!e3)
        d.say("Ada and Bob")
        #expect(d.text == "Mail to Ada and Bob!")
        // In them: they stay as the user left them.
        let e4 = d.edited(to: "Mail to Eda and Bob!")
        #expect(e4)
        d.say("Ada and Bob today")
        #expect(d.isFrozen && d.words == "Ada and Bob")
    }

    @Test func voicesOfBots() throws {
        var patch = BotPatch(voice: .some(BotVoice(id: "v1", name: "Lily")))
        func json(_ p: BotPatch) throws -> [String: Any] { try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(p)) as! [String: Any] }
        #expect((try json(patch)["voice"] as? [String: Any])?["id"] as? String == "v1")
        patch = BotPatch(voice: .some(nil))
        #expect(try json(patch)["voice"] is NSNull)
        #expect(try json(BotPatch(name: "x"))["voice"] == nil)
        #expect(BotVoice().orNil == nil && BotVoice(system: "x").orNil != nil)
    }

    @Test func terms() throws {
        let t = try AcornJSON.decoder.decode([VoiceTerm].self, from: Data(#"[{"id":"1","term":"Kees","say":"Case","heard":["kase"]},{"id":"2","term":"X","heard":null}]"#.utf8))
        #expect(t[0].heard == ["kase"] && t[1].say == "" && t[1].heard.isEmpty)
        #expect(VoiceTermInput.list(" kase, case jansen;\n ,x") == ["kase", "case jansen", "x"])
    }
}
