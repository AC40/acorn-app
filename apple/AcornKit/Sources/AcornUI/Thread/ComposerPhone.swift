#if os(iOS)
import PhotosUI
import SwiftUI

struct ComposerPhoneBar: View {
    @Bindable var model: ComposerModel
    var focused: FocusState<Bool>.Binding
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var fieldWidth: CGFloat = 0
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var showsPhotos = false
    @State private var showsCamera = false
    @State private var hasOpened = false

    var body: some View {
        FloatingGroup(spacing: 10) {
            box
                .padding(.horizontal, isOpen ? 0 : ComposerPhoneMetrics.roomBesideBar)
                .overlay(alignment: .bottomLeading) {
                    Group { if dictates { cancelButton.transition(.pop) } else { attachMenu.transition(.pop) } }
                        .padding(isOpen ? ComposerPhoneMetrics.touchInset : 0)
                }
                .overlay(alignment: .bottomTrailing) {
                    Group { if dictates { doneButton.transition(.pop) } else { ComposerMainButton(model: model).transition(.pop) } }
                        .padding(isOpen ? ComposerPhoneMetrics.touchInset : 0)
                }
                .environment(\.composerButtonsStandInBox, isOpen)
        }
        .animation(Motion.quick, value: model.mainAction)
        .animation(Motion.quick, value: model.canSend)
        .animation(Motion.quick, value: hasFiles)
        .animation(Motion.standard, value: dictates)
        .onChange(of: wantsToBeOpen, initial: true) { before, now in
            if before == now { hasOpened = now } else { withAnimation(Motion.standard) { hasOpened = now } }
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

    private var wantsToBeOpen: Bool { focused.wrappedValue || model.holdsTheFieldOpen }

    private var isOpen: Bool { hasOpened || typeSize.isAccessibilitySize }

    private var hasFiles: Bool { !model.attached.isEmpty || model.attached.reading > 0 }

    private var box: some View {
        VStack(alignment: .leading, spacing: 8) {
            if hasFiles {
                ComposerFileRow(model: model).frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.leading, -6)
            }
            let lines = isOpen ? AnyLayout(VStackLayout(alignment: .trailing, spacing: 8)) : AnyLayout(HStackLayout(alignment: .bottom, spacing: 8))
            lines {
                field
                    .padding(.vertical, 1)
                    .frame(maxWidth: .infinity, minHeight: textScaled(24), alignment: .leading)
                    .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { fieldWidth = $0 }
                tools
                    .frame(minHeight: isOpen ? ComposerPhoneMetrics.buttonInBox : 0)
                    .padding(.horizontal, isOpen ? ComposerPhoneMetrics.roomBesideTools : 0)
            }
        }
        .padding(.leading, ComposerPhoneMetrics.textInset).padding(.trailing, isOpen ? ComposerPhoneMetrics.textInset : 10)
        .padding(.top, hasFiles ? 6 : 10).padding(.bottom, isOpen ? ComposerPhoneMetrics.buttonInset : 10)
        .frame(minHeight: ComposerPhoneMetrics.bar)
        .acornFloating(radius: ComposerPhoneMetrics.bar / 2)
        .typesWhenTapped(focused)
    }

    @ViewBuilder private var tools: some View {
        if dictates {
            DictationLine(state: model.dictation, center: .shared).transition(.swap)
        } else {
            HStack(spacing: 8) {
                if let done = model.dictation.finished {
                    undoButton(done)
                    Spacer(minLength: 0)
                }
                buttons
            }
            .transition(.swap)
        }
    }

    private var field: some View {
        let suggestion = model.suggestion
        return TextField(suggestion == nil ? placeholder : "", text: $model.text, selection: $model.selection, prompt: listening, axis: .vertical)
            .textFieldStyle(.plain)
            .font(.acornMessage)
            .lineLimit(1...10)
            .focused(focused)
            .accessibilityIdentifier("composer.text")
            .accessibilityLabel(suggestion.map { String(localized: "Message. Suggested: \($0)") } ?? model.placeholder)
            .modifier(SuggestionBehind(text: suggestion) { focused.wrappedValue = true })
    }

    private var listening: Text? {
        guard dictates, SpeechCenter.shared.dictation.phase == .listening else { return nil }
        return Text(typeSize.isAccessibilitySize ? String(localized: "Listening…") : model.dictation.status(.listening)).foregroundStyle(AcornColor.inkSecondary)
    }

    private var placeholder: String {
        let words = model.placeholder
        guard fieldWidth > 0, width(words) > fieldWidth, words.contains(model.bot.name) else { return words }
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

    private var dictates: Bool { model.dictation.isOn }

    private var cancelButton: some View {
        Button { model.dictation.discard(.shared) } label: { ComposerRoundLabel(symbol: "xmark") }
            .composerRoundButton()
            .accessibilityLabel("Cancel dictation")
            .accessibilityHint("Stop and take the words out again")
            .accessibilityIdentifier("dictation.cancel")
    }

    private var doneButton: some View {
        let finishing = SpeechCenter.shared.dictation.phase == .finishing
        return Button { Task { await model.dictation.stop(.shared) } } label: {
            ComposerRoundLabel(symbol: "checkmark", weight: .bold, color: finishing ? AcornColor.inkTertiary : AcornColor.onAccent)
        }
        .composerRoundButton(tint: finishing ? nil : AcornColor.accent)
        .disabled(finishing)
        .accessibilityLabel("Stop dictation")
        .accessibilityIdentifier("dictation.done")
        .contextMenu {
            if model.canSend { Button("Send", systemImage: "arrow.up") { model.send() } }
        }
    }

    private func undoButton(_ done: DictationDraft) -> some View {
        Button { model.dictation.undo() } label: {
            Label("Undo", systemImage: "arrow.uturn.backward").lineLimit(1).frame(minHeight: textScaled(24))
        }
        .buttonStyle(.acornLink(.acornCallout))
        .accessibilityLabel("Undo dictation")
        .accessibilityValue(done.count == 1 ? "1 word added. Nothing is sent." : "\(done.count) words added. Nothing is sent.")
        .accessibilityIdentifier("dictation.undo")
    }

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
        .composerRoundButton()
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Add to the message")
        .accessibilityIdentifier("composer.add")
    }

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

enum ComposerPhoneMetrics {
    static var bar: CGFloat { textScaled(46) }
    static var buttonInBox: CGFloat { textScaled(32) }
    static var buttonInset: CGFloat { (bar - buttonInBox) / 2 }
    static var touchInBox: CGFloat { max(buttonInBox, FingerArea.side) }
    static var fingerRoomInBox: CGFloat { (touchInBox - buttonInBox) / 2 }
    static var touchInset: CGFloat { (bar - touchInBox) / 2 }
    static var roomBesideBar: CGFloat { bar + 8 }
    static let textInset: CGFloat = 16
    static var roomBesideTools: CGFloat { buttonInset + buttonInBox + 10 - textInset }
}

extension EnvironmentValues {
    @Entry var composerButtonsStandInBox = false
}

struct ComposerRoundLabel: View {
    var symbol: String
    var size: CGFloat = 17
    var weight: Font.Weight = .medium
    var color = AcornColor.ink
    @Environment(\.composerButtonsStandInBox) private var inBox

    var body: some View {
        let side = inBox ? ComposerPhoneMetrics.buttonInBox : ComposerPhoneMetrics.bar
        Image(systemName: symbol).font(.system(size: size, weight: weight)).foregroundStyle(color)
            .scaleEffect(inBox ? 0.9 : 1)
            .frame(width: side, height: side)
    }
}

private struct ComposerRoundButton: ViewModifier {
    var tint: Color?
    @Environment(\.composerButtonsStandInBox) private var inBox

    func body(content: Content) -> some View {
        content.buttonStyle(.acornFloating(in: Circle(), tint: tint, insideGlass: inBox, fingerRoom: inBox ? ComposerPhoneMetrics.fingerRoomInBox : 0))
    }
}

extension View {
    func composerRoundButton(tint: Color? = nil) -> some View { modifier(ComposerRoundButton(tint: tint)) }
}

private struct SuggestionBehind: ViewModifier {
    var text: String?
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
