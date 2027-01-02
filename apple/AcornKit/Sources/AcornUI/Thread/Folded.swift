import AcornKit
import SwiftUI

struct Foldable<Content: View>: View {
    var text: String
    var item: Item
    var isMarkdown = true
    @ViewBuilder var content: (String) -> Content
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(\.searchMarks) private var marks
    @Environment(\.isHeldOpen) private var isHeldOpen

    var body: some View {
        if !isHeldOpen, let focus, let head = FoldedText.head(text, .message, isMarkdown: isMarkdown) {
            let open = focus.showsWholeText(of: item) || marks.map { !$0.isEmpty && !$0.matches(in: text).isEmpty } == true
            VStack(alignment: .leading, spacing: 8) {
                content(open ? text : head)
                    .mask {
                        if open { Rectangle() } else {
                            VStack(spacing: 0) {
                                Rectangle()
                                LinearGradient(colors: [.black, .black.opacity(0.25)], startPoint: .top, endPoint: .bottom).frame(height: textScaled(44))
                            }
                        }
                    }
                Button(open ? "Show Less" : "Show All") {
                    if open { focus.fold(item) } else { focus.showWholeText(of: item) }
                }
                .buttonStyle(.acornLink)
                .accessibilityLabel(open ? "Show less of this message" : "Show the whole message, \(words) words")
            }
        } else {
            content(text)
        }
    }

    private var words: String { text.split(whereSeparator: \.isWhitespace).count.formatted() }
}
