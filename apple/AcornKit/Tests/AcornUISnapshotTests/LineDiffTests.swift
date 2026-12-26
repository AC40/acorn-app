import Testing
@testable import AcornUI

/// The changed lines of an edit.
struct LineDiffTests {
    private func text(_ lines: some Sequence<String>) -> String { lines.joined(separator: "\n") }

    /// Only the changed line and three lines around it, however long the file is.
    @Test func oneChangedLineInALongFile() {
        let old = (1...2_000).map { "line \($0)" }
        var new = old
        new[999] = "changed"
        let diff = LineDiff(old: text(old), new: text(new))
        #expect(diff.added == 1 && diff.removed == 1)
        #expect(diff.lines == [.unchanged(996), .same("line 997"), .same("line 998"), .same("line 999"), .removed("line 1000"), .added("changed"),
                               .same("line 1001"), .same("line 1002"), .same("line 1003"), .unchanged(997)])
    }

    @Test func changesFarApartKeepWhatIsBetweenThem() {
        let old = (1...30).map(String.init)
        var new = old
        new.remove(at: 4)
        new.insert("new", at: 20)
        let diff = LineDiff(old: text(old), new: text(new))
        #expect(diff.added == 1 && diff.removed == 1)
        #expect(diff.lines == [.same("1"), .same("2"), .same("3"), .same("4"), .removed("5"), .same("6"), .same("7"), .same("8"), .unchanged(10),
                               .same("19"), .same("20"), .same("21"), .added("new"), .same("22"), .same("23"), .same("24"), .unchanged(6)])
    }

    @Test func newAndEmptiedFiles() {
        let made = LineDiff(old: "", new: "a\nb")
        #expect(made.lines == [.added("a"), .added("b")] && made.added == 2 && made.removed == 0)
        let emptied = LineDiff(old: "a\nb", new: "")
        #expect(emptied.lines == [.removed("a"), .removed("b")] && emptied.added == 0 && emptied.removed == 2)
        #expect(LineDiff(old: "a", new: "a").lines == [.same("a")])
    }

    /// Above the bound the shortest list is not looked for, but nothing is lost.
    @Test func aRewrittenFileCountsEveryLine() {
        let old = (1...3_000).map { "old \($0)" }, new = (1...3_000).map { "new \($0)" }
        let diff = LineDiff(old: text(["same"] + old), new: text(["same"] + new))
        #expect(diff.added == 3_000 && diff.removed == 3_000)
        #expect(diff.lines.first == .same("same") && diff.lines.count == 6_001)
    }
}
