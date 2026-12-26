import Foundation
import Testing
@testable import AcornUI

@MainActor
@Suite("What was used last is kept")
struct RecentCacheTests {
    @Test func dropsWhatNobodyAskedForSince() {
        var cache = RecentCache<Int, String>(sure: 3)
        for i in 0..<3 { cache[i] = "\(i)" }
        for i in 3..<20 {
            #expect(cache[0] == "0", "Asked for all the time")
            cache[i] = "\(i)"
            #expect(cache[i - 1] == "\(i - 1)")
        }
        #expect(cache[1] == nil && cache[5] == nil)
    }

    @Test func takesAValueOut() {
        var cache = RecentCache<Int, String>(sure: 1)
        cache[1] = "a"
        cache[2] = "b"
        cache[1] = nil
        cache[2] = nil
        #expect(cache[1] == nil && cache[2] == nil)
    }

    @Test func ofATextThatGrowsOnlyTheLastVersionStays() {
        var cache = TextCache<Int>(sure: 3)
        cache["Another message"] = 0
        var answer = "So"
        for i in 1...50 {
            answer += " \(i)"
            cache[answer] = i
        }
        #expect(cache[answer] == 50 && cache["So 1"] == nil)
        #expect(cache["Another message"] == 0)
        cache["Something else"] = 1
        #expect(cache[answer] == 50, "It does not go on in the next text")
    }

    #if os(macOS)
    /// One long answer must not cost the chats that were open before their texts.
    @Test func aTextThatIsBeingWrittenPushesNothingOut() {
        func content(_ s: String) -> ProseContent { ProseContent(body: .code(s, language: nil)) }
        let opened = content("A message of another chat \(UUID())"), kept = ProseMade.of(opened)
        let view = ProseTextView()
        var answer = "\(UUID())"
        for i in 0..<1000 {
            answer += " \(i)"
            view.show(content(answer))
        }
        #expect(ProseMade.of(opened) === kept)
    }
    #endif
}
