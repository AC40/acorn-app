import Foundation
import Testing
@testable import AcornUI

@Suite("Edges of a chat", .readsTheSource)
struct ChatEdgesTests {
    @Test(arguments: [true, false]) func theVeilGetsLighterAwayFromTheEdgeAndEndsInNothing(blurs: Bool) {
        let veil = EdgeBlur.veil(blurs: blurs)
        #expect(veil.map(\.opacity) == veil.map(\.opacity).sorted(by: >))
        #expect(veil.map(\.location) == veil.map(\.location).sorted())
        #expect(veil.last?.opacity == 0)
    }

    @Test func withoutBlurTheVeilAloneHidesWhatIsBehindTheButtons() {
        #expect(EdgeBlur.veil(blurs: false).first?.opacity == 1)
    }

    @Test func theChatHasNoEdgeOfItsOwn() throws {
        let thread = try #require(try SourceFiles.swift().first { $0.name == "Thread/ThreadView.swift" }).text
        #expect(!thread.contains("CanvasFade"), "use .blursUnderToolbar or .blursBehindField")
        #expect(thread.components(separatedBy: ".blursBehindField()").count == 3, "the same edge behind the field on the Mac and on the iPhone")
    }
}
