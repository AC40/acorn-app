import AcornKit
import Foundation
import Testing
@testable import AcornUI

@Suite("List keys and history")
struct ChatListUITests {
    @Test func historyGoesBackAndForward() {
        var h = NavHistory()
        let t = Date(timeIntervalSince1970: 0)
        h.visit(from: .inbox, to: .bot("a"), at: t)
        h.visit(from: .bot("a"), to: .bot("b"), at: t + 10)
        #expect(h.step(back: true, from: .bot("b")) { _ in true } == .bot("a"))
        #expect(h.step(back: true, from: .bot("a")) { _ in true } == .inbox)
        #expect(h.step(back: true, from: .inbox) { _ in true } == nil)
        #expect(h.step(back: false, from: .inbox) { _ in true } == .bot("a"))
        // A new page ends "forward".
        h.visit(from: .bot("a"), to: .files, at: t + 20)
        #expect(!h.canStep(back: false, from: .files) { _ in true })
    }

    @Test func historySkipsWhatIsGoneOrOnlyPassed() {
        var h = NavHistory()
        let t = Date(timeIntervalSince1970: 0)
        h.visit(from: .inbox, to: .bot("a"), at: t)
        h.visit(from: .bot("a"), to: .bot("b"), at: t + 0.2)
        h.visit(from: .bot("b"), to: .bot("c"), at: t + 5)
        #expect(h.back == [.inbox, .bot("b")])
        #expect(h.step(back: true, from: .bot("c")) { $0 != .bot("b") } == .inbox)
    }
}

@Suite("Library pins")
struct LibraryPrefsTests {
    @Test func pinsFoldsAndOrder() throws {
        var p = LibraryPrefs()
        #expect(p.pinned == [.routines, .meetings, .tasks, .files, .pages, .skills, .usage])
        #expect(p.more.isEmpty)
        #expect(p.visible == p.pinned)
        // A pin keeps the Library's order, not the order of pinning.
        p.setPinned(.usage, false)
        p.setPinned(.skills, false)
        p.setPinned(.usage, true)
        p.setPinned(.routines, false)
        p.setPinned(.inbox, true)
        #expect(p.pinned == [.meetings, .tasks, .files, .pages, .usage])
        p.showsMore = true
        #expect(p.visible == [.meetings, .tasks, .files, .pages, .usage, .routines, .skills])
        p.folded = true
        #expect(p.visible.isEmpty)

        let d = try #require(UserDefaults(suiteName: "library-test-\(UUID())"))
        #expect(LibraryPrefs.load(d) == LibraryPrefs())
        p.save(d)
        #expect(LibraryPrefs.load(d) == p)
        // Nothing pinned is kept as such, not as the defaults.
        p.pins = []
        p.save(d)
        #expect(LibraryPrefs.load(d).pinned.isEmpty)
    }

    /// An install from before Meetings gets the page once; unpinned later, it stays so.
    @Test func aNewPageIsPinnedOnce() throws {
        let d = try #require(UserDefaults(suiteName: "library-test-\(UUID())"))
        d.set(["files"], forKey: LibraryPrefs.pinsKey)
        var p = LibraryPrefs.load(d)
        #expect(p.pinned == [.meetings, .files])
        p.setPinned(.meetings, false)
        p.save(d)
        #expect(LibraryPrefs.load(d).pinned == [.files])
    }
}
