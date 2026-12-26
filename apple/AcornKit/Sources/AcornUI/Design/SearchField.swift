import SwiftUI

/// The search field of a page or a panel: a glass, the text, a button to clear.
struct SearchField: View {
    var prompt: String
    @Binding var text: String
    @FocusState private var types: Bool
    init(_ prompt: String, text: Binding<String>) {
        self.prompt = prompt
        _text = text
    }

    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                .accessibilityHidden(true)
            TextField(prompt, text: $text).textFieldStyle(.plain).font(.acornBody).focused($types)
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
                .autocorrectionDisabled()
                #if os(macOS)
                // As in every search field of the Mac: escape empties it first.
                .onKeyPress(.escape) {
                    guard !text.isEmpty else { return .ignored }
                    text = ""
                    return .handled
                }
                #endif
            if !text.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill").font(.system(size: 12)).foregroundStyle(AcornColor.inkTertiary) }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Clear the search")
            }
        }
        #if os(iOS)
        // Inside a page; the search of a whole page is `acornSearch`.
        .padding(.horizontal, 14).padding(.vertical, 10)
        .acornPill(AcornColor.control, stroke: .clear)
        #else
        .padding(.horizontal, 10).padding(.vertical, 6)
        .acornSurface(radius: Radius.m)
        #endif
        .typesWhenTapped($types)
    }
}

/// A short state on a row: "Now", "Pinned".
struct Tag: View {
    var title: String
    var tint: Color
    init(_ title: String, tint: Color) {
        self.title = title
        self.tint = tint
    }

    var body: some View {
        Text(title).font(.acornMicro).foregroundStyle(tint).lineLimit(1)
            .padding(.horizontal, 6).padding(.vertical, 1.5)
            .acornPill(tint.opacity(0.1), stroke: .clear)
            .fixedSize()
    }
}
