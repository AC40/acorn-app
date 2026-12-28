#if os(iOS)
import PhotosUI
import SwiftUI

/// After Telegram on iOS 26: a round attach button, the message field in
/// a glass capsule, and a round button that is the microphone, send or
/// stop. Each floats on its own over the thread.
///
/// Dictation happens in the same three pieces: the attach button becomes
/// Cancel, the last one Done, and the line under the words shows the sound and
/// the microphone. Nothing is stacked on top of the field.
struct ComposerPhoneBar: View {
    @Bindable var model: ComposerModel
    var focused: FocusState<Bool>.Binding
    @Environment(\.dynamicTypeSize) private var typeSize
    /// The text needs more than one line (stays on until it is empty).
    @State private var manyLines = false
    /// Room for the text next to the buttons.
    @State private var fieldWidth: CGFloat = 0
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var showsPhotos = false
    @State private var showsCamera = false

    var body: some View {
        FloatingGroup(spacing: 10) {
            HStack(alignment: .bottom, spacing: 8) {
                if dictates { cancelButton.transition(.pop) } else { attachMenu.transition(.pop) }
                VStack(alignment: .leading, spacing: 8) {
                    ComposerFileRow(model: model)
                    // One line of text stands next to the buttons; more gets the
                    // whole width, with the buttons under it.
                    let tools = stacked ? AnyLayout(VStackLayout(alignment: .trailing, spacing: 8)) : AnyLayout(HStackLayout(alignment: .bottom, spacing: 8))
                    tools {
                        field
                            .padding(.vertical, 1)
                            .frame(maxWidth: .infinity, minHeight: textScaled(24), alignment: .leading)
                            .onGeometryChange(for: CGSize.self) { $0.size } action: { size in
                                if !stacked || typeSize.isAccessibilitySize { fieldWidth = size.width }
                                // Until the field is empty again: with the whole width
                                // the text may fit one line, and would jump back and forth.
                                if size.height > textScaled(24) * 1.6, !model.text.isEmpty { manyLines = true }
                            }
                            .onChange(of: model.text.isEmpty) { _, empty in if empty { manyLines = false } }
                        if dictates {
                            DictationLine(state: model.dictation, center: .shared).transition(.swap)
                        } else {
                            HStack(alignment: .bottom, spacing: 8) {
                                if let done = model.dictation.finished {
                                    undoButton(done)
                                    Spacer(minLength: 0)
                                }
                                buttons
                            }
                            .transition(.swap)
                        }
                    }
                }
                .padding(.leading, 16).padding(.trailing, 10).padding(.vertical, 10)
                .frame(minHeight: textScaled(46))
                .acornFloating(radius: textScaled(46) / 2)
                if dictates { doneButton.transition(.pop) } else { ComposerMainButton(model: model).transition(.pop) }
            }
        }
        .animation(Motion.quick, value: model.mainAction)
        .animation(Motion.quick, value: model.canSend)
        .animation(Motion.quick, value: stacked)
        .animation(Motion.standard, value: dictates)
        .onChange(of: model.dictation.showsBar) { _, shows in
            // The words keep their lines when the line under them goes.
            if !shows, !model.text.isEmpty, model.text.contains("\n") || width(model.text) > fieldWidth { manyLines = true }
        }
        .photosPicker(isPresented: $showsPhotos, selection: $photoItems, maxSelectionCount: 6, matching: .images)
        .onChange(of: photoItems) { _, items in
            for item in items { addPhoto(item) }
            photoItems = []
        }
        .fullScreenCover(isPresented: $showsCamera) {
            CameraPicker { image in
                model.attached.add(store: model.store) {
                    guard let jpeg = await Self.jpeg(image) else { throw AcornError(code: "photo", message: String(localized: "Couldn't keep that photo."), hint: String(localized: "Take it again.")) }
                    return (Self.photoName(), "image/jpeg", jpeg)
                }
            }
            .ignoresSafeArea()
        }
    }

    /// With very large text the buttons leave no room for words beside them.
    private var stacked: Bool { manyLines || model.dictation.showsBar || model.suggestion != nil || typeSize.isAccessibilitySize }

    private var field: some View {
        let suggestion = model.suggestion
        return TextField(suggestion == nil ? placeholder : "", text: $model.text, selection: $model.selection, prompt: listening, axis: .vertical)
            .textFieldStyle(.plain)
            .font(.acornMessage)
            .lineLimit(1...10)
            .focused(focused)
            .accessibilityIdentifier("composer.text")
            .accessibilityLabel(suggestion.map { String(localized: "Message. Suggested: \($0)") } ?? model.placeholder)
            // A placeholder has one line only; a suggestion must be readable before it is taken.
            .modifier(SuggestionBehind(text: suggestion) { focused.wrappedValue = true })
            .typesWhenTapped(focused)
    }

    /// In the empty field while the microphone is on. It says what happens, so it is
    /// darker than a placeholder.
    private var listening: Text? {
        guard dictates, SpeechCenter.shared.dictation.phase == .listening else { return nil }
        // It has one line only.
        return Text(typeSize.isAccessibilitySize ? String(localized: "Listening…") : model.dictation.status(.listening)).foregroundStyle(AcornColor.inkSecondary)
    }

    /// The placeholder where it fits; it has one line and was cut in the
    /// middle of the bot's name. The name is at the top of the chat as well.
    private var placeholder: String {
        let words = model.placeholder
        guard fieldWidth > 0, !stacked || typeSize.isAccessibilitySize else { return words }
        guard width(words) > fieldWidth, words.contains(model.bot.name) else { return words }
        return model.busy ? String(localized: "Add a message…") : String(localized: "Message…")
    }

    private func width(_ words: String) -> CGFloat {
        (words as NSString).size(withAttributes: [.font: UIFont.preferredFont(forTextStyle: .body)]).width
    }

    @ViewBuilder private var buttons: some View {
        let store = model.store
        if let suggestion = model.suggestion {
            Button("Use") { model.accept(suggestion) }
                .buttonStyle(.plain)
                .font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent)
                .frame(minWidth: textScaled(32), minHeight: textScaled(24)).contentShape(Rectangle())
                .accessibilityLabel("Use the suggested message: \(suggestion)")
                .accessibilityIdentifier("composer.suggestion")
        }
        if model.kind.isChat { ContextRing(bot: model.bot) }
        if store.has(.voice) { DictateButton(isOn: false, action: model.toggleDictation) }
        if model.kind.isChat {
            ComposerBrainButton(model: model) { brain in
                HStack(spacing: 3) {
                    BrainSourceIcon(brain: brain, size: 18)
                    if let level = BrainLevel(brain: brain, models: store.models(for: brain)), let index = level.index {
                        LevelBars(level: index, count: level.values.count)
                    }
                }
                .frame(minWidth: textScaled(24), minHeight: textScaled(24))
                .contentShape(Rectangle())
            }
        }
    }

    // MARK: Dictation

    private var dictates: Bool { model.dictation.isOn }

    private var cancelButton: some View {
        Button { model.dictation.discard(.shared) } label: { ComposerRoundLabel(symbol: "xmark") }
            .buttonStyle(.plain)
            .accessibilityLabel("Cancel dictation")
            .accessibilityHint("Stop and take the words out again")
            .accessibilityIdentifier("dictation.cancel")
    }

    private var doneButton: some View {
        let finishing = SpeechCenter.shared.dictation.phase == .finishing
        return Button { Task { await model.dictation.stop(.shared) } } label: {
            ComposerRoundLabel(symbol: "checkmark", weight: .bold, color: finishing ? AcornColor.inkTertiary : AcornColor.onAccent,
                               tint: finishing ? nil : AcornColor.accent)
        }
        .buttonStyle(.plain)
        .disabled(finishing)
        .accessibilityLabel("Stop dictation")
        .accessibilityIdentifier("dictation.done")
        .contextMenu {
            if model.canSend { Button("Send", systemImage: "arrow.up") { model.send() } }
        }
    }

    /// For a moment after dictation. The words themselves are in the field.
    private func undoButton(_ done: DictationDraft) -> some View {
        Button { model.dictation.undo() } label: {
            Label("Undo", systemImage: "arrow.uturn.backward").lineLimit(1).frame(minHeight: textScaled(24))
        }
        .buttonStyle(.acornLink(.acornCallout))
        .accessibilityLabel("Undo dictation")
        .accessibilityValue(done.count == 1 ? "1 word added. Nothing is sent." : "\(done.count) words added. Nothing is sent.")
        .accessibilityIdentifier("dictation.undo")
    }

    // MARK: Adding

    private var attachMenu: some View {
        Menu {
            if CameraPicker.isAvailable { Button("Take Photo…", systemImage: "camera", action: takePhoto) }
            Button("Photos…", systemImage: "photo") { showsPhotos = true }
            Button("Choose Files…", systemImage: "doc") { model.showsFileImporter = true }
            // The text field offers Paste for text only.
            if UIPasteboard.general.hasImages {
                Divider()
                Button("Paste Image", systemImage: "doc.on.clipboard", action: pasteImages)
            }
        } label: {
            ComposerRoundLabel(symbol: "plus", size: 19)
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Add to the message")
        .accessibilityIdentifier("composer.add")
    }

    /// The pictures on the clipboard, as attachments: a screenshot keeps its
    /// own PNG, a copied photo its JPEG.
    private func pasteImages() {
        let board = UIPasteboard.general
        var added = 0
        for (i, item) in board.items.enumerated() {
            let name = board.numberOfItems > 1 ? "Pasted Image \(i + 1)" : "Pasted Image"
            if let png = item["public.png"] as? Data {
                model.attached.add(name: name + ".png", mime: "image/png", data: png, store: model.store)
            } else if let jpeg = item["public.jpeg"] as? Data {
                model.attached.add(name: name + ".jpg", mime: "image/jpeg", data: jpeg, store: model.store)
            } else if let image = item.values.lazy.compactMap({ $0 as? UIImage ?? ($0 as? Data).flatMap(UIImage.init(data:)) }).first,
                      let png = image.pngData() {
                model.attached.add(name: name + ".png", mime: "image/png", data: png, store: model.store)
            } else { continue }
            added += 1
        }
        if added == 0 { model.app.notice = .init(text: String(localized: "No picture on the clipboard"), symbol: "doc.on.clipboard") } else { Haptics.tap() }
        model.focusField()
    }

    private static func photoName() -> String { "Photo-\(Int(Date().timeIntervalSince1970)).jpg" }

    private static func jpeg(_ image: UIImage) async -> Data? {
        await Task.detached { image.jpegData(compressionQuality: 0.85) }.value
    }

    private func addPhoto(_ item: PhotosPickerItem) {
        model.attached.add(store: model.store) { (Self.photoName(), "image/jpeg", try await item.jpeg()) }
    }

    private func takePhoto() {
        Task {
            if await CameraPicker.allowed() { showsCamera = true } else {
                model.error = .cameraDenied
                Haptics.error()
            }
        }
    }
}

/// A round button beside the field.
struct ComposerRoundLabel: View {
    var symbol: String
    var size: CGFloat = 17
    var weight: Font.Weight = .medium
    var color = AcornColor.ink
    var tint: Color?

    var body: some View {
        Image(systemName: symbol).font(.system(size: size, weight: weight)).foregroundStyle(color)
            .frame(width: textScaled(46), height: textScaled(46))
            .acornFloating(in: Circle(), tint: tint)
            .contentShape(Circle())
    }
}

/// The suggested message in grey where the text will be, in full.
private struct SuggestionBehind: ViewModifier {
    var text: String?
    /// A press on its second line starts typing too.
    var onTap: () -> Void
    func body(content: Content) -> some View {
        ZStack(alignment: .topLeading) {
            if let text {
                Text(text).font(.acornMessage).foregroundStyle(AcornColor.inkTertiary)
                    .lineLimit(4).multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle()).onTapGesture(perform: onTap)
                    .accessibilityHidden(true)
            }
            content
        }
    }
}
#endif
