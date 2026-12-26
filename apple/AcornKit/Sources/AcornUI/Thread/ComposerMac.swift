#if os(macOS)
import AcornBlob
import SwiftUI

/// The Mac's message field: files, text and buttons in one box.
struct ComposerMacBox: View {
    @Bindable var model: ComposerModel

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ComposerFileRow(model: model)
            field
                .padding(.horizontal, 4)
                .padding(.top, 2)
            controls
        }
        .padding(10)
        .background {
            // A click anywhere in the box that is not a button puts the
            // cursor in the field, as in T3 Code or ChatGPT.
            Color.clear.contentShape(Rectangle()).onTapGesture { model.focusField() }
        }
        .acornFloating(radius: Radius.panel)
    }

    private var field: some View {
        let suggestion = model.suggestion, attached = model.attached, store = model.store
        return ComposerTextView(text: $model.text, selection: $model.selection, editor: model.editor,
                                font: .systemFont(ofSize: TextScale.points(14)), maxLines: 12,
                                onKey: model.handleKey,
                                onFiles: { attached.add($0, store: store) },
                                onImage: { attached.add(name: "Pasted Image.png", mime: "image/png", data: $0, store: store) },
                                onLongText: model.addPaste,
                                onDropTargeted: { model.focus.draft.dropOnField = $0 },
                                onPage: { model.focus.scroller?.page($0) },
                                dictating: model.dictation.original, onUndoDictation: { model.dictation.discard(.shared) })
            .overlay(alignment: .topLeading) {
                if model.text.isEmpty {
                    HStack(spacing: 8) {
                        Text(model.placeholder)
                            .font(.acornMessage)
                            .foregroundStyle(AcornColor.inkTertiary)
                            .lineLimit(1)
                            .allowsHitTesting(false)
                        if let suggestion {
                            Button { model.accept(suggestion) } label: { KeyCap("tab").fixedSize() }
                                .buttonStyle(.plain)
                                .help("Use this suggestion (⇥): \(suggestion)")
                                .accessibilityIdentifier("composer.suggestion")
                        }
                    }
                    .accessibilityHidden(true)
                }
            }
            .accessibilityLabel(suggestion == nil ? model.placeholder : String(localized: "Message \(model.bot.name)…"))
            .accessibilityHint(suggestion.map { "Suggested: \($0). Press Tab to use it." } ?? "")
    }

    private var controls: some View {
        HStack(spacing: 6) {
            attachMenu
            if model.kind.isChat {
                ComposerBrainButton(model: model) { BrainChipLabel(brain: $0, height: textScaled(28)) }
                ContextRing(bot: model.bot)
            }
            Spacer(minLength: 4)
            if model.escapeArmed != nil, !model.text.isEmpty {
                Text("Esc again to stop").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.rust).lineLimit(1).fixedSize()
            }
            if model.store.has(.voice) || model.dictation.isOn { DictateButton(isOn: model.dictation.isOn, action: model.toggleDictation) }
            if model.busy, model.canSend, model.edit == nil, model.escapeArmed == nil, let alternate = model.alternate {
                // Both main actions, as the keys do them.
                let sendKey = model.around.sendKey
                ViewThatFits(in: .horizontal) {
                    Text("\(sendKey.keys) \(model.primary.title) · \(sendKey.alternateKeys) \(alternate.title)")
                    Text("\(sendKey.alternateKeys) \(alternate.title)")
                    EmptyView()
                }
                .font(.acornMicro)
                .foregroundStyle(AcornColor.inkTertiary)
                .lineLimit(1)
                .accessibilityHidden(true)
                .transition(.opacity)
            }
            ComposerMainButton(model: model)
        }
        .animation(Motion.quick, value: model.busy)
        .animation(Motion.quick, value: model.mainAction)
    }

    private var attachMenu: some View {
        Menu {
            Button("Choose Files…", systemImage: "doc") { model.showsFileImporter = true }
            Divider()
            Button("Capture a Window…", systemImage: "macwindow") { model.capture(.window) }
            Button("Capture Part of the Screen…", systemImage: "rectangle.dashed") { model.capture(.area) }
        } label: {
            Image(systemName: "plus").font(.system(size: 14, weight: .semibold)).foregroundStyle(AcornColor.inkSecondary)
                .frame(width: textScaled(28), height: textScaled(28))
                .background(AcornColor.control, in: Circle())
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Add files or a screenshot")
        .accessibilityLabel("Add to the message")
        .accessibilityIdentifier("composer.add")
    }
}
#endif
