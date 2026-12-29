import AcornKit
import SwiftUI

struct TextEditorSheet: View {
    var title: String
    @State var text: String
    var note: String?
    var save: (String) async throws -> Void
    @State private var saver = SheetSaver()
    @State private var before = ""
    @State private var asks = false
    @Environment(\.dismiss) private var dismiss
    @FocusState private var focused: Bool

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 640, height: 560), onCancel: { if text == before { dismiss() } else { asks = true } },
                      confirm: SheetConfirm(String(localized: "Save"), disabled: text == before || saver.isSaving) { saver.save(then: { dismiss() }) { try await save(text) } }) {
            VStack(alignment: .leading, spacing: 8) {
                if let error = saver.error { ErrorMessageView(error) }
                TextEditor(text: $text).font(.acornBody).foregroundStyle(AcornColor.ink).scrollContentBackground(.hidden).focused($focused)
                    .padding(10).acornSurface()
                    .accessibilityLabel(title)
                if let note { Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.horizontal, 4) }
            }
            .padding(20)
            .background(AcornColor.canvas)
        }
        .onAppear { before = text; focused = true }
        .interactiveDismissDisabled(text != before)
        .confirmationDialog("Discard your changes?", isPresented: $asks, titleVisibility: .visible) { Button("Discard", role: .destructive) { dismiss() } }
    }
}
