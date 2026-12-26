#if os(iOS)
import SwiftUI
import UIKit

/// The whole text of a message, to select parts of it: the system's menu on
/// the selection copies or shares it, and the selected part can become a
/// quote. (On the phone a long press on a message opens its menu, so text is
/// selected here.)
struct SelectTextSheet: View {
    var text: String
    /// Nil where nobody can be answered (a task, a side question).
    var onQuote: ((String) -> Void)?
    @State private var part = ""
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold(String(localized: "Select Text"), cancelTitle: String(localized: "Done"), confirm: onQuote.map { quote in
            SheetConfirm(String(localized: "Quote"), disabled: part.isEmpty) {
                quote(part)
                dismiss()
            }
        }) {
            VStack(alignment: .leading, spacing: 10) {
                Text(onQuote == nil ? "Hold a word, then drag the ends over the part you want."
                                    : "Hold a word, then drag the ends over the part you want. Copy it, or quote it in your answer.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                SelectableText(text: String(MarkdownCache.shared.attributed(text).characters), selected: $part)
            }
            .padding(.horizontal, 16)
        }
        .acornPartSheet()
    }
}

private struct SelectableText: UIViewRepresentable {
    var text: String
    @Binding var selected: String

    func makeUIView(context: Context) -> UITextView {
        let v = UITextView()
        v.isEditable = false
        v.backgroundColor = .clear
        v.font = .preferredFont(forTextStyle: .body)
        v.adjustsFontForContentSizeCategory = true
        v.textColor = UIColor(AcornColor.ink)
        v.textContainer.lineFragmentPadding = 0
        v.delegate = context.coordinator
        v.text = text
        return v
    }

    func updateUIView(_ v: UITextView, context: Context) { context.coordinator.parent = self }
    func makeCoordinator() -> Coordinator { Coordinator(self) }

    final class Coordinator: NSObject, UITextViewDelegate {
        var parent: SelectableText
        init(_ parent: SelectableText) { self.parent = parent }
        func textViewDidChangeSelection(_ v: UITextView) {
            let part = (v.text as NSString).substring(with: v.selectedRange).trimmingCharacters(in: .whitespacesAndNewlines)
            Task { @MainActor in if parent.selected != part { parent.selected = part } }
        }
    }
}
#endif
