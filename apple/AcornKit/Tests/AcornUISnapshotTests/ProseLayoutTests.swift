#if os(macOS)
import AppKit
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

/// A message must be as high as its text after every change of the width: a
/// window that is resized, a side panel that opens beside the thread.
@MainActor
@Suite("Message height", .serialized)
struct ProseLayoutTests {
    @Observable final class Model { var panel: CGFloat = 0; var shows = true }

    struct Host: View {
        var model: Model
        let texts = (1...6).map { n in "Message \(n): " + String(repeating: "three facts about Lisbon, and the 60-step counter with a 4-second pause ", count: n) }
        var body: some View {
            HStack(spacing: 0) {
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 14) {
                        ForEach(texts, id: \.self) { t in
                            HStack(alignment: .top) {
                                Color.red.frame(width: 26, height: 26)
                                VStack(alignment: .leading) { MarkdownView(t).environment(\.isMessageText, true) }
                                    .frame(maxWidth: .infinity, alignment: .leading)
                            }
                            .frame(maxWidth: 760).frame(maxWidth: .infinity)
                        }
                    }
                    .padding(24)
                }
                .defaultScrollAnchor(.bottom)
                if model.panel > 0 { Color.blue.frame(width: model.panel).transition(.move(edge: .trailing)) }
            }
        }
    }

    func texts(in v: NSView) -> [ProseTextView] { (v as? ProseTextView).map { [$0] } ?? v.subviews.flatMap(texts) }

    @Test func followsEveryWidth() async {
        _ = NSApplication.shared
        let model = Model()
        let host = NSHostingView(rootView: Host(model: model).environment(ThreadFocus()))
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 900, height: 800), styleMask: [.borderless, .resizable], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = host
        w.orderBack(nil)
        var wrong: [String] = []
        for (i, step) in [(900, 0), (900, 400), (900, 300), (900, 0), (700, 300), (700, 0), (1100, 340), (640, 0), (1000, 300), (1000, 0), (820, 0), (821, 0), (1240, 340), (1000, 0)].enumerated() {
            w.setContentSize(NSSize(width: step.0, height: 800))
            if i % 2 == 0 { model.panel = CGFloat(step.1) } else { withAnimation(.easeOut(duration: 0.15)) { model.panel = CGFloat(step.1) } }
            try? await Task.sleep(for: .milliseconds(450))
            var off = measure()
            // A busy machine needs longer for the same layout.
            for _ in 0..<10 where !off.isEmpty { try? await Task.sleep(for: .milliseconds(300)); off = measure() }
            wrong += off.map { "step \(i) \(step): \($0)" }
        }
        #expect(texts(in: host).count >= 4)
        #expect(wrong.isEmpty, "\(wrong.joined(separator: "\n"))")
        w.close()

        func measure() -> [String] {
            texts(in: host).compactMap { t in
                let kept = t.size(width: t.frame.width).height
                let fresh = ProseTextView()
                fresh.textStorage?.setAttributedString(t.attributedString())
                let need = fresh.size(width: t.frame.width).height
                return abs(t.frame.height - need) <= 2 ? nil : "frame \(t.frame.size), container \(t.textContainer?.size.width ?? 0), kept \(kept), needs \(need), \(t.string.prefix(10))"
            }
        }
    }
}
#endif
