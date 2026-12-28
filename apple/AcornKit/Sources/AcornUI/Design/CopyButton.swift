import SwiftUI

struct CopyButton: View {
    private var text: () async -> String?
    private var title: String?
    private var keepsStyle = false
    @State private var copied = false

    init(text: String, title: String? = nil, keepsStyle: Bool = false) {
        self.text = { text }
        self.title = title
        self.keepsStyle = keepsStyle
    }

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
            let picture = Image(systemName: copied ? "checkmark" : "doc.on.doc").contentTransition(.symbolSwap).frame(width: textScaled(18))
            if let title { Label { Text(title) } icon: { picture } } else { picture }
        }
        .modifier(Plain(on: title == nil && !keepsStyle))
        .help(title ?? String(localized: "Copy"))
        .accessibilityLabel(copied ? String(localized: "Copied") : title ?? String(localized: "Copy"))
    }

    private struct Plain: ViewModifier {
        var on: Bool
        func body(content: Content) -> some View { if on { content.buttonStyle(.borderless) } else { content } }
    }
}
