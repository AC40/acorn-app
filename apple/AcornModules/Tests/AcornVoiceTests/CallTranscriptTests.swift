import Testing
@testable import AcornVoice

@Suite("What a call shows")
struct CallTranscriptTests {
    private func worker(_ state: String, _ more: [String: String] = [:]) -> [String: String] {
        more.merging(["lk.agent.state": state]) { $1 }
    }

    private func bot(_ c: inout CallTranscript, _ text: String, _ segment: String = "b1", isFinal: Bool = false) {
        c.hear(.init(segment: segment, text: text), fromUser: false, isFinal: isFinal)
    }

    @Test func aTurnGoesFromTheUserToTheBotAndBack() {
        var c = CallTranscript()
        c.update(worker("listening"))
        c.hear(.init(segment: "u1", text: "What is"), fromUser: true, isFinal: false)
        #expect(c.partialTranscript == "What is" && c.turns.isEmpty)
        c.hear(.init(segment: "u1", text: " What is on today? "), fromUser: true, isFinal: true)
        #expect(c.partialTranscript.isEmpty && c.turns.map(\.text) == ["What is on today?"])
        c.update(worker("thinking", ["acorn.activity": "Reading the calendar"]))
        #expect(c.state == .thinking && c.statusDetail == "Reading the calendar")
        c.update(worker("speaking", ["acorn.activity": "Reading the calendar"]))
        bot(&c, "Two things.")
        #expect(c.reply?.text == "Two things." && c.statusDetail == nil)
        bot(&c, "Two things.", isFinal: true)
        c.update(worker("listening"))
        #expect(c.turns.map(\.role) == [.user, .bot] && c.reply == nil && c.state == .listening)
    }

    @Test func aReplyThatIsCutOffStaysOnceWithItsLastWords() {
        var c = CallTranscript()
        c.update(worker("speaking"))
        bot(&c, "You have two things this")
        c.update(worker("listening"))
        #expect(c.turns.map(\.text) == ["You have two things this"] && c.reply == nil)
        // What was really spoken comes late, and is shorter.
        bot(&c, "You have two", isFinal: true)
        #expect(c.turns.map(\.text) == ["You have two"] && c.reply == nil)
        c.update(worker("speaking"))
        bot(&c, "You have two dogs.", "b2", isFinal: true)
        #expect(c.turns.map(\.text) == ["You have two", "You have two dogs."])
    }

    @Test func endingKeepsWhatTheBotHadSaid() {
        var c = CallTranscript()
        c.update(worker("speaking"))
        bot(&c, "One moment")
        c.end()
        #expect(c.state == .idle && c.turns.map(\.text) == ["One moment"] && c.reply == nil)
    }

    @Test func theModeOfThisCallWinsOverTheSettings() {
        var c = CallTranscript()
        // Nothing chosen: the settings decide, and nobody has to be told.
        #expect(c.join(worker("listening", ["acorn.mode": "name_only"])) == nil)
        #expect(c.inputMode == .nameOnly)
        // Chosen before the worker was there.
        c = CallTranscript()
        c.choose(.pushToTalk)
        #expect(c.join(worker("listening", ["acorn.mode": "hands_free"])) == .pushToTalk)
        #expect(c.inputMode == .pushToTalk)
        // Later the bot was asked to change it.
        c.update(worker("listening", ["acorn.mode": "name_only"]))
        #expect(c.inputMode == .nameOnly)
        // Not while the user holds the button.
        c.isTalking = true
        c.update(worker("listening", ["acorn.mode": "hands_free"]))
        #expect(c.inputMode == .nameOnly)
    }

    @Test func theWorkerSaysWhetherANameIsNeeded() {
        var c = CallTranscript()
        c.update(worker("listening", ["acorn.open": "1", "acorn.error": "No credits left."]))
        #expect(c.inConversation && !c.nameEachTime && c.notice == "No credits left.")
        c.update(worker("listening", ["acorn.open": "never", "acorn.error": ""]))
        #expect(!c.inConversation && c.nameEachTime && c.notice == nil)
    }

    @Test func aLateStepDoesNotHideTheConversation() {
        var c = CallTranscript()
        c.state = .preparing
        c.prepare("Connecting…")
        #expect(c.statusDetail == "Connecting…")
        c.update(worker("listening"))
        c.prepare("Waiting for the voice…")
        #expect(c.state == .listening && c.statusDetail == nil)
    }
}
