import AcornKit
import SwiftUI

/// Markdown of a message, folded to its start when it is very long.
struct FoldableMarkdown: View {
    var text: String
    var item: Item
    var limit: FoldedText.Limit
    var font: Font = .acornMessage
    var fills = true
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(\.searchMarks) private var marks

    var body: some View {
        if text.utf8.count > 700, let focus, folds(focus), let head = FoldedText.head(text, limit) {
            let open = focus.unfolded.contains(item.id) || marks.map { !$0.isEmpty && !$0.matches(in: text).isEmpty } == true
            VStack(alignment: .leading, spacing: 8) {
                MarkdownView(open ? text : head, font: font, fills: fills)
                    .mask {
                        if open { Rectangle() } else {
                            // The last lines fade: there is more.
                            VStack(spacing: 0) {
                                Rectangle()
                                LinearGradient(colors: [.black, .black.opacity(0.25)], startPoint: .top, endPoint: .bottom).frame(height: textScaled(44))
                            }
                        }
                    }
                Button {
                    if open {
                        focus.unfolded.remove(item.id)
                        focus.refolded = .init(itemId: item.id, seq: item.seq)
                    } else { focus.unfolded.insert(item.id) }
                } label: {
                    HStack(spacing: 5) {
                        Text(open ? "Show Less" : "Show All · \(words) words")
                        Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(open ? 180 : 0))
                    }
                    .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.accent)
                    .frame(minHeight: 24).contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(open ? "Show less of this message" : "Show the whole message, \(words) words")
            }
        } else {
            MarkdownView(text, font: font, fills: fills)
        }
    }

    private var words: String { text.split(whereSeparator: \.isWhitespace).count.formatted() }

    /// An answer that is new, or was the last one when the thread opened, is
    /// there to be read: it stays whole.
    private func folds(_ focus: ThreadFocus) -> Bool {
        guard item.kind == .assistantMessage else { return true }
        return item.status != .streaming && item.seq < focus.foldsBefore
    }
}
