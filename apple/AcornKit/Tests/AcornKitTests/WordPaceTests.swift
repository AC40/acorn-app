import Foundation
import Testing
@testable import AcornKit

@Suite("Words of an answer, one after the other")
struct WordPaceTests {
    private func beats(_ pace: inout WordPace, most: Int = 1000) -> Int {
        var n = 0
        while pace.hasMore, n < most {
            pace.step()
            n += 1
        }
        return n
    }

    @Test func oneWordPerBeatAndNeverHalfAWord() {
        var pace = WordPace()
        pace.take("One two thr", isFinished: false)
        #expect(pace.shown == "")
        pace.step()
        #expect(pace.shown == "One")
        pace.step()
        #expect(pace.shown == "One two" && !pace.hasMore)
        pace.take("One two three four", isFinished: false)
        #expect(beats(&pace) == 1 && pace.shown == "One two three")
        pace.take("One two three four", isFinished: true)
        #expect(beats(&pace) == 1 && pace.shown == "One two three four")
    }

    @Test func aBacklogIsGoneInTenBeats() {
        let text = (1...500).map { "word\($0)" }.joined(separator: " ")
        var pace = WordPace()
        pace.take(text, isFinished: true)
        #expect(beats(&pace) == 10 && pace.shown == text)
    }

    @Test func aLinkComesAsAWhole() {
        let text = "See [the old archive](https://example.com/a_(b)) for more"
        var pace = WordPace(), seen: Set<String> = []
        for end in text.indices {
            pace.take(String(text[..<end]), isFinished: false)
            while pace.hasMore { pace.step(); seen.insert(pace.shown) }
        }
        #expect(seen.contains("See"))
        #expect(seen.allSatisfy { !$0.contains("[") || $0.contains("a_(b))") })
    }

    @Test func textWithoutSpacesIsShownToo() {
        var pace = WordPace()
        pace.take("港の古い壁", isFinished: false)
        #expect(beats(&pace) == 5 && pace.shown == "港の古い壁")
    }

    @Test func aTextThatWasReplacedIsShownAtOnce() {
        var pace = WordPace()
        pace.take("One two three ", isFinished: false)
        pace.step()
        pace.take("Another text", isFinished: false)
        #expect(pace.shown == "Another text" && !pace.hasMore)
    }

    @Test func aChatOpenedInTheMiddleOfALinkWaitsForItsEnd() {
        var pace = WordPace()
        pace.showAll("See [the old arch", isFinished: false)
        #expect(pace.shown == "See ")
        pace.take("See [the old archive](https://example.com) for", isFinished: false)
        #expect(beats(&pace) > 0 && pace.shown == "See [the old archive](https://example.com)")
        pace.showAll("See [the old arch", isFinished: true)
        #expect(pace.shown == "See [the old arch")
    }

    @Test(arguments: ["Let x be in [0, 1) and then ", "[", "See [a name that is longer than sixty letters, which is really a lot of them](https://example.com/x) "])
    func shownWordsNeverGoAway(_ start: String) {
        let text = start + String(repeating: "more words ", count: 20) + "[a](b) end"
        var pace = WordPace(), before = ""
        for end in text.indices {
            pace.take(String(text[..<end]), isFinished: false)
            while pace.hasMore { pace.step() }
            #expect(pace.shown.hasPrefix(before))
            before = pace.shown
        }
        pace.take(text, isFinished: true)
        while pace.hasMore { pace.step() }
        #expect(pace.shown == text)
    }

    @Test(arguments: [(40, 40), (40, 95), (40, 7), (1, 30), (0, 0)])
    func theEndOfAFadeShowsEveryGlyph(letters: Int, places: Int) {
        let end = NewWordsEdge(letters: letters, reach: NewWordsEdge.reach(over: letters))
        #expect(end.isPast && (0..<places).allSatisfy { end.opacity(at: $0, of: places) == 1 })
        let start = NewWordsEdge(letters: 40, reach: 0)
        #expect(!start.isPast && start.opacity(at: 0, of: 95) == 0)
    }
}
