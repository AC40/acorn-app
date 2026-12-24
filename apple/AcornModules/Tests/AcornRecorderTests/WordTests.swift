import Foundation
import Testing
@testable import AcornRecorder

struct EchoTests {
    @Test func theLoudspeakerIsTakenOut() {
        let others = words("we should move the launch to Tuesday because the page is late", from: 10)
        #expect(EchoFilter.clean(words("we should move the lunch to Tuesday because the page is late", from: 10.2), others: others).isEmpty)
        // Badly heard, but most of it.
        #expect(EchoFilter.clean(words("we should prove the launch to choose day because the page is late", from: 10.15), others: others).isEmpty)
    }

    @Test func ownWordsStay() {
        let others = words("we should move the launch to Tuesday", from: 10)
        let own = words("I think Tuesday is fine for me", from: 12.5)
        #expect(EchoFilter.clean(own, others: others) == own)
        // Said again a moment later: no echo.
        let again = words("move the launch to Tuesday", from: 13)
        #expect(EchoFilter.clean(again, others: others) == again)
        // One equal word at the same moment is chance.
        let both = words("yes but the budget is gone", from: 10)
        #expect(EchoFilter.clean(both, others: words("okay the yes thing", from: 10)) == both)
        #expect(EchoFilter.clean([], others: others).isEmpty)
    }

    @Test func echoAndOwnWordsInOnePiece() {
        let others = words("so the budget is ten thousand euros", from: 5)
        let me = words("so the budget is ten thousand euros", from: 5.2) + words("that is too much for us", from: 7.6)
        #expect(TranscriptBuilder.text(EchoFilter.clean(me, others: others)) == "that is too much for us")
    }
}

struct PlaceTests {
    @Test func theRestsAreAddedAgain() {
        // Heard 0...5 at 10 s of the recording, then on from 60 s.
        let places = [(heard: 0.0, at: 10.0), (heard: 5.0, at: 60.0)]
        func at(_ from: Double, _ to: Double) -> [Double] {
            let w = TrackRecognizer.place([HeardWord(raw: "a", start: from, end: to)], places)[0]
            return [w.start, w.end]
        }
        #expect(at(1, 1.5) == [11, 11.5])
        #expect(at(6, 6.5) == [61, 61.5])
        // A first word that seems to begin in the rest.
        #expect(at(3, 5.5) == [60, 60.5])
        #expect(TrackRecognizer.place([HeardWord(raw: "a", start: 1, end: 2)], [])[0].start == 1)
    }
}

struct BuilderTests {
    private typealias S = TranscriptSegment

    @Test func aLineGrowsAndBecomesFinal() {
        var b = TranscriptBuilder(room: false)
        let a = b.heard(words("hello", from: 1), final: false, from: .others)
        #expect(a == [S(key: "others-1", startMs: 1000, endMs: 1250, speaker: .others, text: "hello", final: false)])
        // Not more often than people can read.
        #expect(b.heard(words("hello all", from: 1), final: false, from: .others).isEmpty)
        #expect(b.heard(words("hello all of you", from: 1), final: false, from: .others).first?.text == "hello all of you")
        let f = b.heard(words("Hello, all of you.", from: 1), final: true, from: .others)
        #expect(f.map(\.key) == ["others-1"] && f[0].final && f[0].text == "Hello, all of you.")
        #expect(b.heard(words("next", from: 5), final: false, from: .others).first?.key == "others-2")
    }

    @Test func ownWordsWithNobodyElseComeAtOnce() {
        var b = TranscriptBuilder(room: false)
        #expect(b.heard(words("I start", from: 1), final: false, from: .me).first?.speaker == .me)
        #expect(b.heard(words("I start now.", from: 1), final: true, from: .me).first?.final == true)
    }

    @Test func anEchoWaitsForTheOthersAndGoes() {
        var b = TranscriptBuilder(room: false)
        b.othersSpeak(from: 10, to: 13)
        let text = "we should move the launch to Tuesday"
        #expect(b.heard(words(text, from: 10.2), final: false, from: .me).isEmpty)
        #expect(b.heard(words(text, from: 10.2), final: true, from: .me).isEmpty)
        let out = b.heard(words(text, from: 10), final: true, from: .others)
        #expect(out.map(\.speaker) == [.others])
    }

    @Test func bothAtOnceAreBothWrittenDown() {
        var b = TranscriptBuilder(room: false)
        b.othersSpeak(from: 10, to: 12)
        #expect(b.heard(words("no wait that is wrong", from: 10.2), final: true, from: .me).isEmpty)
        let out = b.heard(words("we should move the launch", from: 10), final: true, from: .others)
        #expect(out.map(\.text) == ["we should move the launch", "no wait that is wrong"])
    }

    @Test func aLineThatWasShownIsTakenAway() {
        var b = TranscriptBuilder(room: false)
        // Shown before anybody knew that the others speak.
        let shown = b.heard(words("we should move the launch", from: 10.2), final: false, from: .me)
        #expect(shown.count == 1)
        b.othersSpeak(from: 10, to: 12)
        _ = b.heard(words("we should move the launch", from: 10.2), final: true, from: .me)
        let out = b.heard(words("we should move the launch", from: 10), final: true, from: .others)
        #expect(out.contains(S(key: shown[0].key, startMs: 0, endMs: 0, speaker: .me, text: "", final: true)))
    }

    @Test func nobodyWaitsForEver() {
        var b = TranscriptBuilder(room: false)
        b.othersSpeak(from: 10, to: 12)
        #expect(b.heard(words("hello", from: 10), final: true, from: .me).isEmpty)
        #expect(b.tick(20).isEmpty)
        #expect(b.tick(26).map(\.text) == ["hello"])
        #expect(b.heard(words("bye", from: 11), final: true, from: .me).isEmpty)
        #expect(b.finish().map(\.text) == ["bye"])
    }

    @Test func aLongRestMakesTwoLinesWithTheirOwnKeys() {
        var b = TranscriptBuilder(room: false)
        let out = b.heard(words("one two", from: 1) + words("three four", from: 9), final: true, from: .others)
        #expect(out.map(\.text) == ["one two", "three four"] && Set(out.map(\.key)).count == 2 && out[1].startMs == 9000)
    }

    @Test func aRoomHasOneSpeakerAndNoEcho() {
        var b = TranscriptBuilder(room: true)
        #expect(b.heard(words("hello", from: 1), final: true, from: .me).map(\.speaker) == [.others])
    }

    @Test func hoursDoNotPileUp() {
        var b = TranscriptBuilder(room: false)
        for i in 0..<20_000 {
            let t = Double(i) * 0.5
            b.othersSpeak(from: t, to: t + 0.1)
            _ = b.heard(words("a b c", from: t, step: 0.1), final: true, from: .others)
        }
        #expect(MemoryLayout.size(ofValue: b) < 1000 && b.kept < 1000)
    }

    @Test func onlyVoiceOpensTheGate() {
        var g = VoiceGate()
        func hear(_ rms: Double, _ times: Int) -> [Bool] { (0..<times).map { _ in g.hear(rms) } }
        #expect(!hear(0.0004, 50).contains(true))
        #expect(hear(0.05, 1) == [true])
        // Short rests between words stay open, a long one closes.
        #expect(!hear(0.0004, 10).contains(false))
        #expect(hear(0.0004, 10).last == false)
        // A minute without a rest stays open.
        #expect(!hear(0.05, 600).contains(false))
    }
}
