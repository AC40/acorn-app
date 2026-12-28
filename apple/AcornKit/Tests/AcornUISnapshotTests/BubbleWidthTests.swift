#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite struct BubbleWidthTests {
    private func content(_ text: String) -> ProseContent {
        ProseContent(body: .blocks(MarkdownCache.shared.blocks(for: text)), size: 15, color: .black)
    }

    @Test(arguments: ["What is on this picture?", "And one more, right after", "This one is refused", "1, 2 yes\n\n3. move evening to 11pm\n4. a skill for it", "One\n\nTwo\n\nThree", "- a\n- b"])
    func aShortTextIsAsWideAsItsWords(_ text: String) {
        let view = ProseTextView()
        view.show(content(text))
        var seen: [CGFloat] = []
        for width in [532, 24, ProseTextView.unlimited, 532, 400] as [CGFloat] { seen.append(view.size(width: width).width) }
        #expect(seen[0] < 250 && seen[2] < 250 && seen[3] < 250 && seen[4] < 250, "\(seen)")
    }

    @Test func theBubbleHugsIt() {
        let host = NSHostingView(rootView: HStack(spacing: 0) {
            ProseText(content: content("What is on this picture?"), fills: false).padding(.horizontal, 14).fixedSize(horizontal: false, vertical: true)
        }.frame(maxWidth: 560, alignment: .trailing))
        host.frame = CGRect(x: 0, y: 0, width: 560, height: 100)
        host.layoutSubtreeIfNeeded()
        func text(_ v: NSView) -> ProseTextView? { (v as? ProseTextView) ?? v.subviews.lazy.compactMap(text).first }
        let width = text(host)?.frame.width ?? 0
        #expect(width > 0 && width < 250, "\(width)")
    }
}
#endif
