import SwiftUI

/// Copies a text and shows a tick for a moment.
struct CopyButton: View {
    /// Nil: there is nothing to copy, and the caller shows why.
    private var text: () async -> String?
    private var title: String?
    @State private var copied = false

    /// `title`: words next to the picture; the caller gives the button its look then.
    init(text: String, title: String? = nil) {
        self.text = { text }
        self.title = title
    }

    /// Asks for the text only when somebody wants it.
    init(text: @escaping () async -> String?) { self.text = text }

    var body: some View {
        Button {
            Task {
                guard let text = await text() else { return }
                Clipboard.copy(text)
                Haptics.success()
                withAnimation(Motion.quick) { copied = true }
                try? await Task.sleep(for: .seconds(1.5))
                withAnimation(Motion.quick) { copied = false }
            }
        } label: {
            let picture = Image(systemName: copied ? "checkmark" : "doc.on.doc").contentTransition(.symbolEffect(.replace)).frame(width: textScaled(18))
            if let title { Label { Text(title) } icon: { picture } } else { picture }
        }
        .modifier(Plain(on: title == nil))
        .help(title ?? String(localized: "Copy"))
        .accessibilityLabel(copied ? String(localized: "Copied") : title ?? String(localized: "Copy"))
    }

    private struct Plain: ViewModifier {
        var on: Bool
        func body(content: Content) -> some View { if on { content.buttonStyle(.borderless) } else { content } }
    }
}
